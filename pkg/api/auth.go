package api

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"github.com/google/uuid"
)

const (
	apiTokenAudience = "masa-oracle-api"
	apiTokenIssuer   = "masa-oracle"
)

type apiTokenClaims struct {
	jwt.RegisteredClaims
}

func (api *API) Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isPublicRoute(c.Request.URL.Path) {
			c.Next()
			return
		}

		tokenString, err := bearerToken(c.GetHeader("Authorization"))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Valid bearer token required"})
			return
		}

		if err := validateAccessToken(tokenString, api.Config.APIKey, api.NodeID); err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired bearer token"})
			return
		}

		c.Next()
	}
}

func (api *API) IssueAccessToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		providedKey := strings.TrimSpace(c.GetHeader("X-API-Key"))
		if providedKey == "" || subtle.ConstantTimeCompare([]byte(providedKey), []byte(api.Config.APIKey)) != 1 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Valid API key required"})
			return
		}

		token, err := issueAccessToken(api.Config.APIKey, api.NodeID, api.Config.TokenTTL, time.Now())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to issue access token"})
			return
		}

		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"accessToken": token,
			"expiresIn":   int64(api.Config.TokenTTL.Seconds()),
			"tokenType":   "Bearer",
		})
	}
}

func bearerToken(authorizationHeader string) (string, error) {
	parts := strings.Fields(authorizationHeader)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", fmt.Errorf("malformed authorization header")
	}
	return parts[1], nil
}

func issueAccessToken(secret, nodeID string, ttl time.Duration, now time.Time) (string, error) {
	claims := apiTokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{apiTokenAudience},
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			Issuer:    apiTokenIssuer,
			NotBefore: jwt.NewNumericDate(now),
			Subject:   nodeID,
		},
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func validateAccessToken(tokenString, secret, nodeID string) error {
	claims := &apiTokenClaims{}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	token, err := parser.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return err
	}
	if !token.Valid {
		return fmt.Errorf("token is invalid")
	}
	if !claims.VerifyAudience(apiTokenAudience, true) {
		return fmt.Errorf("token audience is invalid")
	}
	if !claims.VerifyIssuer(apiTokenIssuer, true) {
		return fmt.Errorf("token issuer is invalid")
	}
	if claims.Subject != nodeID {
		return fmt.Errorf("token subject is invalid")
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil || claims.NotBefore == nil {
		return fmt.Errorf("required token timestamps are missing")
	}

	return nil
}

func isPublicRoute(path string) bool {
	return path == "/auth" ||
		path == "/health" ||
		path == "/status" ||
		path == "/swagger" ||
		strings.HasPrefix(path, "/swagger/")
}
