package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	data_types "github.com/masa-finance/masa-oracle/pkg/workers/types"
)

const (
	adapterContractVersion = "0.1"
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
		normalizedData, err := normalizeWorkData(request.WorkType, request.Data)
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

func normalizeWorkData(workType data_types.WorkerType, data json.RawMessage) ([]byte, error) {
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
		if err := validatePublicHTTPURL(request.URL); err != nil {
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

func validatePublicHTTPURL(rawURL string) error {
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

	hostname := strings.ToLower(parsedURL.Hostname())
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") {
		return fmt.Errorf("localhost is not allowed")
	}
	if ip := net.ParseIP(hostname); ip != nil {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("private or local IP addresses are not allowed")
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
