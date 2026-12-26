package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
)

func TestIssueAccessTokenAndAuthenticate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	config := &APIConfig{
		APIKey:   testAPIKey,
		TokenTTL: time.Minute,
	}
	api := &API{Config: config, NodeID: "peer-1"}
	router := gin.New()
	router.Use(api.Authenticate())
	router.POST("/auth", api.IssueAccessToken())
	router.GET("/protected", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	unauthorizedRequest := httptest.NewRequest(http.MethodPost, "/auth", nil)
	unauthorizedRequest.Header.Set("X-API-Key", "wrong-key")
	unauthorizedResponse := httptest.NewRecorder()
	router.ServeHTTP(unauthorizedResponse, unauthorizedRequest)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("wrong API key status = %d, want %d", unauthorizedResponse.Code, http.StatusUnauthorized)
	}

	tokenRequest := httptest.NewRequest(http.MethodPost, "/auth", nil)
	tokenRequest.Header.Set("X-API-Key", testAPIKey)
	tokenResponse := httptest.NewRecorder()
	router.ServeHTTP(tokenResponse, tokenRequest)
	if tokenResponse.Code != http.StatusOK {
		t.Fatalf("token status = %d, want %d: %s", tokenResponse.Code, http.StatusOK, tokenResponse.Body.String())
	}

	var tokenBody struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(tokenResponse.Body.Bytes(), &tokenBody); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenBody.AccessToken == "" {
		t.Fatal("access token is empty")
	}

	protectedRequest := httptest.NewRequest(http.MethodGet, "/protected", nil)
	protectedRequest.Header.Set("Authorization", "Bearer "+tokenBody.AccessToken)
	protectedResponse := httptest.NewRecorder()
	router.ServeHTTP(protectedResponse, protectedRequest)
	if protectedResponse.Code != http.StatusNoContent {
		t.Fatalf("protected status = %d, want %d: %s", protectedResponse.Code, http.StatusNoContent, protectedResponse.Body.String())
	}
}

func TestAuthenticateRejectsMalformedBearerHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	api := &API{
		Config: &APIConfig{APIKey: testAPIKey},
		NodeID: "peer-1",
	}
	router := gin.New()
	router.Use(api.Authenticate())
	router.GET("/protected", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	headers := []string{"", "Bearer", "Basic abc", "Bearer one two"}
	for _, header := range headers {
		t.Run(strings.ReplaceAll(header, " ", "_"), func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			request.Header.Set("Authorization", header)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestValidateAccessTokenRejectsUnexpectedAlgorithmAndExpiry(t *testing.T) {
	now := time.Now()
	baseClaims := apiTokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{apiTokenAudience},
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
			IssuedAt:  jwt.NewNumericDate(now),
			Issuer:    apiTokenIssuer,
			NotBefore: jwt.NewNumericDate(now),
			Subject:   "peer-1",
		},
	}

	wrongAlgorithmToken, err := jwt.NewWithClaims(jwt.SigningMethodHS512, baseClaims).SignedString([]byte(testAPIKey))
	if err != nil {
		t.Fatalf("sign wrong-algorithm token: %v", err)
	}
	if err := validateAccessToken(wrongAlgorithmToken, testAPIKey, "peer-1"); err == nil {
		t.Fatal("validateAccessToken() accepted HS512 token")
	}

	expiredClaims := baseClaims
	expiredClaims.ExpiresAt = jwt.NewNumericDate(now.Add(-time.Minute))
	expiredToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, expiredClaims).SignedString([]byte(testAPIKey))
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	if err := validateAccessToken(expiredToken, testAPIKey, "peer-1"); err == nil {
		t.Fatal("validateAccessToken() accepted expired token")
	}
}
