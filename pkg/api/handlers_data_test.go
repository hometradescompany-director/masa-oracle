package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	data_types "github.com/masa-finance/masa-oracle/pkg/workers/types"
)

func TestSearchTweetsRecentUsesSynchronousDispatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	distributor := &fakeWorkDistributor{
		response: data_types.WorkResponse{
			Data:         map[string]interface{}{"tweets": []interface{}{}},
			WorkerPeerId: "worker-1",
		},
	}
	api := &API{WorkManager: distributor}
	router := gin.New()
	router.POST("/api/v1/data/twitter/tweets/recent", api.SearchTweetsRecent())

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/data/twitter/tweets/recent",
		strings.NewReader(`{"query":"masa","count":1}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if len(distributor.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(distributor.requests))
	}
	if distributor.requests[0].WorkType != data_types.Twitter {
		t.Fatalf("work type = %q, want %q", distributor.requests[0].WorkType, data_types.Twitter)
	}
}
