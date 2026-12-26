package api

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/masa-finance/masa-oracle/docs"
	"github.com/masa-finance/masa-oracle/pkg/pubsub"
	"github.com/masa-finance/masa-oracle/pkg/workers"

	"github.com/gin-contrib/cors"

	"path/filepath"
	"runtime"

	"github.com/masa-finance/masa-oracle/node"
	swaggerFiles "github.com/swaggo/files"     // swagger embed files
	ginSwagger "github.com/swaggo/gin-swagger" // ginSwagger middleware
)

//go:embed templates/*.html
var htmlTemplates embed.FS

// SetupRoutes configures the router with all API routes.
// It takes an OracleNode instance and returns a configured gin.Engine.
// Routes are added for peers, ads, subscriptions, node data, public keys,
// topics, the DHT, node status, and serving HTML pages. Middleware is added
// for CORS and templates.
func SetupRoutes(node *node.OracleNode, workerManager *workers.WorkHandlerManager, pubkeySubscriptionHandler *pubsub.PublicKeySubscriptionHandler) (*gin.Engine, error) {
	if node == nil || node.Host == nil {
		return nil, fmt.Errorf("API requires an initialized oracle node")
	}

	config, err := LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("load API config: %w", err)
	}

	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()

	API := NewAPI(node, workerManager, pubkeySubscriptionHandler, config)

	if len(config.AllowedOrigins) > 0 {
		corsConfig := cors.Config{
			AllowMethods: []string{"GET", "POST", "PUT", "OPTIONS"},
			AllowHeaders: []string{"Content-Type", "Origin", "Authorization", "X-API-Key"},
			MaxAge:       12 * time.Hour,
		}
		if len(config.AllowedOrigins) == 1 && config.AllowedOrigins[0] == "*" {
			corsConfig.AllowAllOrigins = true
		} else {
			corsConfig.AllowOrigins = config.AllowedOrigins
		}
		router.Use(cors.New(corsConfig))
	}
	router.Use(SecurityHeaders(), RequestTimeout(2*time.Minute))
	authLimiter := RateLimit(newRateLimiter(authRateLimit, rateLimitWindow))
	workLimiter := RateLimit(newRateLimiter(workRateLimit, rateLimitWindow))
	router.Use(func(c *gin.Context) {
		switch c.Request.URL.Path {
		case "/auth":
			authLimiter(c)
		case "/api/v1/work":
			workLimiter(c)
		}
	})
	router.Use(API.Authenticate())

	// Serving html
	templ := template.Must(template.ParseFS(htmlTemplates, "templates/*.html"))
	router.SetHTMLTemplate(templ)

	// Update Swagger info
	docs.SwaggerInfo.Host = "" // Leave this empty for relative URLs
	docs.SwaggerInfo.BasePath = "/api/v1"
	docs.SwaggerInfo.Schemes = []string{"http", "https"}

	setupSwaggerHandler(router)

	v1 := router.Group("/api/v1")
	{

		// @Summary Get list of peers
		// @Description Retrieves a list of peers connected to the node
		// @Tags Peers
		// @Accept  json
		// @Produce  json
		// @Success 200 {array} string "List of peer IDs"
		// @Router /peers [get]
		v1.GET("/peers", API.GetPeersHandler())

		// @Summary Get peer addresses
		// @Description Retrieves a list of peer addresses connected to the node
		// @Tags Peers
		// @Accept  json
		// @Produce  json
		// @Success 200 {array} string "List of peer addresses"
		// @Router /peer/addresses [get]
		v1.GET("/peer/addresses", API.GetPeerAddresses())

		// @Summary Search Followers by Twitter Username
		// @Description Retrieves followers from a specific Twitter profile.
		// @Tags Twitter
		// @Accept  json
		// @Produce  json
		// @Param   username   path    string  true  "Twitter Username"
		// @Param   count   query   int     false  "Maximum number of users to return"  default(20)
		// @Success 200 {array} Profile "Array of profiles a user has as followers"
		// @Failure 400 {object} ErrorResponse "Invalid username or error fetching followers"
		// @Router /data/twitter/followers/{username} [get]
		v1.GET("/data/twitter/followers/:username", API.SearchTwitterFollowers())

		// @Summary Search Twitter Profile
		// @Description Retrieves tweets from a specific Twitter profile
		// @Tags Twitter
		// @Accept  json
		// @Produce  json
		// @Param   username   path    string  true  "Twitter Username"
		// @Success 200 {array} Tweet "List of tweets from the profile"
		// @Failure 400 {object} ErrorResponse "Invalid username or error fetching tweets"
		// @Router /data/twitter/profile/{username} [get]
		v1.GET("/data/twitter/profile/:username", API.SearchTweetsProfile())

		// @Summary Search recent tweets
		// @Description Retrieves recent tweets based on query parameters, supporting advanced search options
		// @Tags Twitter
		// @Accept json
		// @Produce json
		// @Param body body object true "Search Query"
		// @Success 200 {array} Tweet "List of recent tweets"
		// @Failure 400 {object} ErrorResponse "Invalid query or error fetching tweets"
		// @Router /data/twitter/tweets/recent [post]
		// @Param body body object true "Search Query" SchemaExample({"query": "#MasaNode", "count": 10})
		// @Example hashtag {"query": "#MasaNode", "count": 10}
		// @Example mention {"query": "@getmasafi", "count": 10}
		// @Example fromUser {"query": "from:getmasafi", "count": 10}
		// @Example toUser {"query": "to:getmasafi", "count": 10}
		// @Example language {"query": "Masa lang:en", "count": 10}
		// @Example dateRange {"query": "Masa since:2021-01-01 until:2021-12-31", "count": 10}
		// @Example excludeRetweets {"query": "Masa -filter:retweets", "count": 10}
		// @Example minLikes {"query": "Masa min_faves:100", "count": 10}
		// @Example minRetweets {"query": "Masa min_retweets:50", "count": 10}
		// @Example keywordExclusion {"query": "Masa -moon", "count": 10}
		// @Example orOperator {"query": "Masa OR Oracle", "count": 10}
		// @Example geoLocation {"query": "Masa geocode:37.781157,-122.398720,1mi", "count": 10}
		// @Example urlInclusion {"query": "url:\"http://example.com\"", "count": 10}
		// @Example questionFilter {"query": "Masa ?", "count": 10}
		// @Example safeSearch {"query": "Masa filter:safe", "count": 10}
		v1.POST("/data/twitter/tweets/recent", API.SearchTweetsRecent())

		// @Summary Web Data
		// @Description Retrieves data from the web
		// @Tags Web
		// @Accept  json
		// @Produce  json
		// @Param   url   body    object  true  "Web Data Request"  example({"url": "https://hedgey.finance/"})
		// @Success 200 {object} WebDataResponse "Successfully retrieved web data"
		// @Failure 400 {object} ErrorResponse "Invalid URL or error fetching web data"
		// @Router /data/web [post]
		v1.POST("/data/web", API.WebData())

		// @Summary Submit a work request
		// @Description Submits a supported work request through the versioned integration contract
		// @Tags Work
		// @Accept json
		// @Produce json
		// @Param body body object true "Work request"
		// @Success 200 {object} map[string]interface{} "Work result"
		// @Failure 400 {object} ErrorResponse "Invalid request"
		// @Failure 413 {object} ErrorResponse "Request too large"
		// @Router /work [post]
		v1.POST("/work", API.SubmitWork())

		// @Summary Get DHT Data
		// @Description Retrieves data from the DHT (Distributed Hash Table)
		// @Tags DHT
		// @Accept  json
		// @Produce  json
		// @Success 200 {object} DHTResponse "Successfully retrieved data from DHT"
		// @Failure 400 {object} ErrorResponse "Error retrieving data from DHT"
		// @Router /dht [get]
		v1.GET("/dht", API.GetFromDHT())

		// @Summary Post to DHT
		// @Description Adds data to the DHT (Distributed Hash Table)
		// @Tags DHT
		// @Accept  json
		// @Produce  json
		// @Param   data   body    string  true  "Data to store in DHT"
		// @Success 200 {object} SuccessResponse "Successfully added data to DHT"
		// @Failure 400 {object} ErrorResponse "Error adding data to DHT"
		// @Router /dht [post]
		v1.POST("/dht", API.PostToDHT())

		// @Summary Node Data
		// @Description Retrieves data from the node
		// @Tags Node
		// @Accept  json
		// @Produce  json
		// @Success 200 {object} NodeDataResponse "Successfully retrieved node data"
		// @Failure 400 {object} ErrorResponse "Error retrieving node data"
		// @Router /node/data [get]
		v1.GET("/node/data", API.GetNodeDataHandler())

		// @Summary Get Node Data by Peer ID
		// @Description Retrieves data for a specific node identified by peer ID
		// @Tags Node
		// @Accept  json
		// @Produce  json
		// @Param   peerid   path    string  true  "Peer ID"
		// @Success 200 {object} NodeDataResponse "Successfully retrieved node data by peer ID"
		// @Failure 400 {object} ErrorResponse "Error retrieving node data by peer ID"
		// @Router /node/data/{peerid} [get]
		v1.GET("/node/data/:peerid", API.GetNodeHandler())

		// @Summary Update Node Status
		// @Description Updates the status of the node
		// @Tags Node
		// @Accept  json
		// @Produce  json
		// @Param   status   body    string  true  "Status to update"
		// @Success 200 {object} SuccessResponse "Successfully updated node status"
		// @Failure 400 {object} ErrorResponse "Error updating node status"
		// @Router /node/status [post]
		v1.POST("/node/status", API.PostNodeStatusHandler())

		// @Summary Get Public Keys
		// @Description Retrieves a list of public keys from the node
		// @Tags PublicKeys
		// @Accept  json
		// @Produce  json
		// @Success 200 {array} string "Successfully retrieved public keys"
		// @Failure 400 {object} ErrorResponse "Error retrieving public keys"
		// @Router /publickeys [get]
		v1.GET("/publickeys", API.GetPublicKeysHandler())

		// @Summary Publish Public Key
		// @Description Publishes a new public key to the node
		// @Tags PublicKeys
		// @Accept  json
		// @Produce  json
		// @Param   publickey   body    string  true  "Public Key to publish"
		// @Success 200 {object} SuccessResponse "Successfully published public key"
		// @Failure 400 {object} ErrorResponse "Error publishing public key"
		// @Router /publickey/publish [post]
		v1.POST("/publickey/publish", API.PublishPublicKeyHandler())

		// @Summary Create New Topic
		// @Description Creates a new discussion topic
		// @Tags Topics
		// @Accept  json
		// @Produce  json
		// @Param   topic   body    Topic  true  "Topic to create"
		// @Success 201 {object} TopicResponse "Successfully created new topic"
		// @Failure 400 {object} ErrorResponse "Error creating new topic"
		// @Router /topic/create [post]
		v1.POST("/topic/create", API.CreateNewTopicHandler())

		// @Summary Post to a Topic
		// @Description Adds a post to an existing discussion topic
		// @Tags Topics
		// @Accept  json
		// @Produce  json
		// @Param   post   body    Post  true  "Post content"
		// @Success 200 {object} PostResponse "Successfully added post to topic"
		// @Failure 400 {object} ErrorResponse "Error adding post to topic"
		// @Router /topic/post [post]
		v1.POST("/topic/post", API.PostToTopicHandler())

		// @Summary Get Blocks
		// @Description Retrieves the list of blocks from the blockchain
		// @Tags Blocks
		// @Accept  json
		// @Produce  json
		// @Success 200 {object} Blocks "Successfully retrieved blocks"
		// @Failure 400 {object} ErrorResponse "Error retrieving blocks"
		// @Router /blocks [get]
		v1.GET("/blocks", API.GetBlocks())

		// @Summary Get Block by Hash
		// @Description Retrieves a specific block from the blockchain using its hash
		// @Tags Blocks
		// @Accept  json
		// @Produce  json
		// @Param   blockHash   path    string  true  "Hash of the block to retrieve"
		// @Success 200 {object} BlockResponse "Successfully retrieved block"
		// @Failure 400 {object} ErrorResponse "Invalid block hash"
		// @Failure 500 {object} ErrorResponse "Error retrieving block"
		// @Router /blocks/{blockHash} [get]
		v1.GET("/blocks/:blockHash", API.GetBlockByHash())

		// @note a test route
		v1.POST("/test", API.Test())

	}

	// @Summary Node Status Page
	// @Description Retrieves the status page of the node
	// @Tags Status
	// @Accept  html
	// @Produce  html
	// @Success 200 {object} string "Successfully retrieved node status page"
	// @Failure 400 {object} ErrorResponse "Error retrieving node status page"
	// @Router /status [get]
	router.GET("/status", API.NodeStatusPageHandler())

	// @Summary Chat Page
	// @Description Renders the chat page for user interaction with the AI
	// @Tags Chat
	// @Accept  html
	// @Produce  html
	// @Param
	// @Success 200 {object} string "Successfully rendered chat page"
	// @Failure 500 {object} ErrorResponse "Error rendering chat page"
	// @Router /chat [get]
	router.GET("/chat", API.ChatPageHandler())

	// @Summary Issue an API access token
	// @Description Exchanges the configured X-API-Key credential for a short-lived bearer token
	// @Tags Authentication
	// @Accept  json
	// @Produce  json
	// @Success 200 {object} map[string]interface{} "Successfully issued access token"
	// @Failure 401 {object} ErrorResponse "Invalid API key"
	// @Router /auth [post]
	router.POST("/auth", API.IssueAccessToken())

	// @Summary Health Check
	// @Description Checks the health status of the API
	// @Tags Health
	// @Accept  json
	// @Produce  json
	// @Success 200 {object} map[string]bool "API health status"
	// @Router /health [get]
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
		})
	})

	return router, nil
}

func setupSwaggerHandler(router *gin.Engine) {
	// Get the current file's directory
	_, currentFile, _, _ := runtime.Caller(0)
	currentDir := filepath.Dir(currentFile)

	// Construct the path to the swagger.html file
	swaggerTemplate := filepath.Join(currentDir, "templates", "swagger.html")

	// Create a custom handler that serves our HTML file
	customHandler := func(c *gin.Context) {
		if c.Request.URL.Path == "/swagger" || c.Request.URL.Path == "/swagger/" || c.Request.URL.Path == "/swagger/index.html" {
			c.File(swaggerTemplate)
			return
		}

		// For other swagger-related paths, use the default handler
		if strings.HasPrefix(c.Request.URL.Path, "/swagger/") {
			ginSwagger.WrapHandler(swaggerFiles.Handler)(c)
			return
		}

		// If it's not a swagger path, pass it to the next handler
		c.Next()
	}

	// Use our custom handler for all /swagger paths
	router.GET("/swagger", customHandler)
	router.GET("/swagger/*any", customHandler)
}
