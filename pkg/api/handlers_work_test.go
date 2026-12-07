package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
