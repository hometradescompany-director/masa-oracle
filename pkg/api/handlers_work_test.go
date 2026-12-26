package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/masa-finance/masa-oracle/node"
	data_types "github.com/masa-finance/masa-oracle/pkg/workers/types"
)

type fakeWorkDistributor struct {
	requests []data_types.WorkRequest
	response data_types.WorkResponse
}

func (fake *fakeWorkDistributor) DistributeWork(_ *node.OracleNode, request data_types.WorkRequest) data_types.WorkResponse {
	fake.requests = append(fake.requests, request)
	return fake.response
}

func TestSubmitWorkDispatchesSupportedRequest(t *testing.T) {
	stubLookup(t, "93.184.216.34")
	gin.SetMode(gin.TestMode)
	distributor := &fakeWorkDistributor{
		response: data_types.WorkResponse{
			Data:         map[string]interface{}{"title": "Example"},
			WorkerPeerId: "worker-1",
		},
	}
	api := &API{
		Config:      &APIConfig{MaxRequestBodyBytes: 1024},
		WorkManager: distributor,
	}
	router := gin.New()
	router.POST("/api/v1/work", api.SubmitWork())

	requestBody := `{"workType":"web","data":{"url":"https://example.com","depth":1}}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/work", strings.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if len(distributor.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(distributor.requests))
	}
	if distributor.requests[0].WorkType != data_types.Web {
		t.Fatalf("work type = %q, want %q", distributor.requests[0].WorkType, data_types.Web)
	}
	if distributor.requests[0].RequestId == "" {
		t.Fatal("request ID is empty")
	}
	if !bytes.Equal(distributor.requests[0].Data, []byte(`{"url":"https://example.com","depth":1}`)) {
		t.Fatalf("request data = %s", distributor.requests[0].Data)
	}

	var body struct {
		Version      string                 `json:"version"`
		RequestID    string                 `json:"requestId"`
		WorkType     data_types.WorkerType  `json:"workType"`
		Data         map[string]interface{} `json:"data"`
		WorkerPeerID string                 `json:"workerPeerId"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Version != adapterContractVersion {
		t.Fatalf("version = %q, want %q", body.Version, adapterContractVersion)
	}
	if body.RequestID != distributor.requests[0].RequestId {
		t.Fatalf("response request ID = %q, want %q", body.RequestID, distributor.requests[0].RequestId)
	}
	if body.WorkType != data_types.Web || body.WorkerPeerID != "worker-1" {
		t.Fatalf("unexpected response metadata: %#v", body)
	}
}

func TestSubmitWorkRejectsInvalidAndOversizedRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name       string
		body       string
		maxBytes   int64
		wantStatus int
	}{
		{
			name:       "unsupported work type",
			body:       `{"workType":"test","data":{"value":true}}`,
			maxBytes:   1024,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "empty data",
			body:       `{"workType":"web","data":{}}`,
			maxBytes:   1024,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing web URL",
			body:       `{"workType":"web","data":{"depth":1}}`,
			maxBytes:   1024,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "private web URL",
			body:       `{"workType":"web","data":{"url":"http://127.0.0.1","depth":1}}`,
			maxBytes:   1024,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "multiple JSON values",
			body:       `{"workType":"web","data":{"url":"https://example.com"}} {}`,
			maxBytes:   1024,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "oversized request",
			body:       `{"workType":"web","data":{"url":"https://example.com"}}`,
			maxBytes:   16,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			distributor := &fakeWorkDistributor{}
			api := &API{
				Config:      &APIConfig{MaxRequestBodyBytes: test.maxBytes},
				WorkManager: distributor,
			}
			router := gin.New()
			router.POST("/api/v1/work", api.SubmitWork())

			request := httptest.NewRequest(http.MethodPost, "/api/v1/work", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if len(distributor.requests) != 0 {
				t.Fatalf("dispatched %d requests, want 0", len(distributor.requests))
			}
		})
	}
}

func TestNormalizeWorkDataAppliesBoundedDefaults(t *testing.T) {
	normalized, err := normalizeWorkData(
		context.Background(),
		data_types.TwitterFollowers,
		json.RawMessage(`{"username":" masa "}`),
	)
	if err != nil {
		t.Fatalf("normalizeWorkData() error = %v", err)
	}

	var request struct {
		Username string `json:"username"`
		Count    int    `json:"count"`
	}
	if err := json.Unmarshal(normalized, &request); err != nil {
		t.Fatalf("decode normalized data: %v", err)
	}
	if request.Username != "masa" || request.Count != 20 {
		t.Fatalf("normalized request = %#v, want trimmed username and count 20", request)
	}
}

func TestSubmitWorkMapsWorkerAvailabilityErrors(t *testing.T) {
	stubLookup(t, "93.184.216.34")
	gin.SetMode(gin.TestMode)
	distributor := &fakeWorkDistributor{
		response: data_types.WorkResponse{
			Error:        "no eligible workers found",
			WorkerPeerId: "worker-1",
		},
	}
	api := &API{
		Config:      &APIConfig{MaxRequestBodyBytes: 1024},
		WorkManager: distributor,
	}
	router := gin.New()
	router.POST("/api/v1/work", api.SubmitWork())

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/work",
		strings.NewReader(`{"workType":"web","data":{"url":"https://example.com"}}`),
	)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusServiceUnavailable, response.Body.String())
	}
}

func stubLookup(t *testing.T, addrs ...string) {
	t.Helper()
	original := lookupIPAddrs
	t.Cleanup(func() { lookupIPAddrs = original })
	lookupIPAddrs = func(context.Context, string) ([]net.IPAddr, error) {
		resolved := make([]net.IPAddr, 0, len(addrs))
		for _, addr := range addrs {
			resolved = append(resolved, net.IPAddr{IP: net.ParseIP(addr)})
		}
		return resolved, nil
	}
}

func TestValidatePublicHTTPURLChecksResolvedAddresses(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		addrs   []string
		wantErr bool
	}{
		{"public host", "https://example.com", []string{"93.184.216.34"}, false},
		{"resolves to loopback", "https://rebind.example", []string{"127.0.0.1"}, true},
		{"one private among public", "https://mixed.example", []string{"93.184.216.34", "10.0.0.5"}, true},
		{"cgnat literal", "http://100.64.0.1", nil, true},
		{"mapped loopback literal", "http://[::ffff:127.0.0.1]", nil, true},
		{"metadata literal", "http://169.254.169.254/latest", nil, true},
		{"trailing dot localhost", "http://localhost./", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubLookup(t, tt.addrs...)
			err := validatePublicHTTPURL(context.Background(), tt.url)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidatePublicHTTPURLFailsClosedOnLookupError(t *testing.T) {
	original := lookupIPAddrs
	t.Cleanup(func() { lookupIPAddrs = original })
	lookupIPAddrs = func(context.Context, string) ([]net.IPAddr, error) { return nil, errors.New("nxdomain") }
	if err := validatePublicHTTPURL(context.Background(), "https://nope.example"); err == nil {
		t.Fatal("expected error")
	}
}

func TestRateLimitRejectsAfterLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RateLimit(newRateLimiter(2, time.Minute)))
	router.POST("/auth", func(c *gin.Context) { c.Status(http.StatusOK) })

	var codes []int
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/auth", nil)
		req.RemoteAddr = "203.0.113.7:5555"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		codes = append(codes, rec.Code)
		if i == 2 && rec.Header().Get("Retry-After") == "" {
			t.Fatal("missing Retry-After")
		}
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("codes = %v", codes)
	}

	req := httptest.NewRequest(http.MethodPost, "/auth", nil)
	req.RemoteAddr = "203.0.113.8:1"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("other client code = %d", rec.Code)
	}
}
