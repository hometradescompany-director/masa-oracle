package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	data_types "github.com/masa-finance/masa-oracle/pkg/workers/types"
)

const (
	adapterContractVersion = "0.2"
	maxSocialResultCount   = 100
	maxWebDepth            = 3
)

type submitWorkRequest struct {
	WorkType data_types.WorkerType `json:"workType"`
	Data     json.RawMessage       `json:"data"`
}

func (api *API) SubmitWork() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, api.Config.MaxRequestBodyBytes)

		var request submitWorkRequest
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Request body exceeds configured limit"})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
			return
		}
		if err := ensureSingleJSONValue(decoder); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Request body must contain one JSON object"})
			return
		}
		if !isSupportedWorkType(request.WorkType) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported work type"})
			return
		}
		normalizedData, err := normalizeWorkData(c.Request.Context(), request.WorkType, request.Data)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		requestID, response, err := api.dispatchWorkRequest(request.WorkType, normalizedData)
		if err != nil {
			handleError(c, "Failed to dispatch integration work", err)
			return
		}
		if response.Error != "" {
			status, message := workErrorStatus(response.Error)
			c.JSON(status, gin.H{
				"version":      adapterContractVersion,
				"requestId":    requestID,
				"error":        message,
				"workerPeerId": response.WorkerPeerId,
			})
			return
		}
		if isEmptyWorkData(response.Data) {
			c.JSON(http.StatusNotFound, gin.H{
				"version":      adapterContractVersion,
				"requestId":    requestID,
				"error":        "No data returned",
				"workerPeerId": response.WorkerPeerId,
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"version":      adapterContractVersion,
			"requestId":    requestID,
			"workType":     request.WorkType,
			"data":         response.Data,
			"workerPeerId": response.WorkerPeerId,
		})
	}
}

func ensureSingleJSONValue(decoder *json.Decoder) error {
	var trailing json.RawMessage
	err := decoder.Decode(&trailing)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("multiple JSON values")
}

func isJSONObject(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal(data, &value) == nil && len(value) > 0
}

func normalizeWorkData(ctx context.Context, workType data_types.WorkerType, data json.RawMessage) ([]byte, error) {
	if !isJSONObject(data) {
		return nil, fmt.Errorf("data must be a non-empty JSON object")
	}

	switch workType {
	case data_types.Web:
		request := struct {
			URL   string `json:"url"`
			Depth int    `json:"depth"`
		}{}
		if err := decodeStrictJSON(data, &request); err != nil {
			return nil, fmt.Errorf("invalid web data: %w", err)
		}
		request.URL = strings.TrimSpace(request.URL)
		if err := validatePublicHTTPURL(ctx, request.URL); err != nil {
			return nil, fmt.Errorf("invalid web URL: %w", err)
		}
		if request.Depth == 0 {
			request.Depth = 1
		}
		if request.Depth < 1 || request.Depth > maxWebDepth {
			return nil, fmt.Errorf("web depth must be between 1 and %d", maxWebDepth)
		}
		return json.Marshal(request)
	case data_types.Twitter:
		request := struct {
			Query string `json:"query"`
			Count int    `json:"count"`
		}{}
		if err := decodeStrictJSON(data, &request); err != nil {
			return nil, fmt.Errorf("invalid Twitter search data: %w", err)
		}
		request.Query = strings.TrimSpace(request.Query)
		if request.Query == "" {
			return nil, fmt.Errorf("Twitter query is required")
		}
		if request.Count < 1 || request.Count > maxSocialResultCount {
			return nil, fmt.Errorf("Twitter count must be between 1 and %d", maxSocialResultCount)
		}
		return json.Marshal(request)
	case data_types.TwitterFollowers:
		request := struct {
			Username string `json:"username"`
			Count    int    `json:"count"`
		}{}
		if err := decodeStrictJSON(data, &request); err != nil {
			return nil, fmt.Errorf("invalid Twitter followers data: %w", err)
		}
		request.Username = strings.TrimSpace(request.Username)
		if request.Username == "" {
			return nil, fmt.Errorf("Twitter username is required")
		}
		if request.Count == 0 {
			request.Count = 20
		}
		if request.Count < 1 || request.Count > maxSocialResultCount {
			return nil, fmt.Errorf("Twitter count must be between 1 and %d", maxSocialResultCount)
		}
		return json.Marshal(request)
	case data_types.TwitterProfile:
		request := struct {
			Username string `json:"username"`
		}{}
		if err := decodeStrictJSON(data, &request); err != nil {
			return nil, fmt.Errorf("invalid Twitter profile data: %w", err)
		}
		request.Username = strings.TrimSpace(request.Username)
		if request.Username == "" {
			return nil, fmt.Errorf("Twitter username is required")
		}
		return json.Marshal(request)
	default:
		return nil, fmt.Errorf("unsupported work type")
	}
}

func decodeStrictJSON(data []byte, target interface{}) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return ensureSingleJSONValue(decoder)
}

// lookupIPAddrs is replaceable in tests.
var lookupIPAddrs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("fc00::/7"),
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	if !addr.IsValid() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// validatePublicHTTPURL rejects non-public targets, resolving hostnames and failing closed
// when any resolved address is non-public or resolution fails. Workers must still pin
// the validated address, since resolution can change after this check.
func validatePublicHTTPURL(ctx context.Context, rawURL string) error {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return fmt.Errorf("scheme must be http or https")
	}
	if parsedURL.Hostname() == "" {
		return fmt.Errorf("host is required")
	}
	if parsedURL.User != nil {
		return fmt.Errorf("embedded credentials are not allowed")
	}

	hostname := strings.TrimSuffix(strings.ToLower(parsedURL.Hostname()), ".")
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") {
		return fmt.Errorf("localhost is not allowed")
	}
	if addr, err := netip.ParseAddr(hostname); err == nil {
		if !isPublicAddr(addr) {
			return fmt.Errorf("private or local IP addresses are not allowed")
		}
		return nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := lookupIPAddrs(lookupCtx, hostname)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("host could not be resolved")
	}
	for _, resolved := range addrs {
		addr, ok := netip.AddrFromSlice(resolved.IP)
		if !ok || !isPublicAddr(addr) {
			return fmt.Errorf("host resolves to a private or local IP address")
		}
	}

	return nil
}

func isSupportedWorkType(workType data_types.WorkerType) bool {
	switch workType {
	case data_types.Twitter, data_types.TwitterFollowers, data_types.TwitterProfile, data_types.Web:
		return true
	default:
		return false
	}
}
