package auth

import (
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type AuthHandlers struct {
	authMiddleware       AuthMiddleware
	streamAuthMiddleware StreamAuthMiddleware
	rateLimiter          *RateLimiter
	username             string
	password             string
	jwtSecret            []byte
	disabled             bool
}

func NewAuthHandlers(authMiddleware AuthMiddleware, streamAuthMiddleware StreamAuthMiddleware, rateLimiter *RateLimiter, username, password string, jwtSecret []byte, disabled bool) *AuthHandlers {
	return &AuthHandlers{
		authMiddleware:       authMiddleware,
		streamAuthMiddleware: streamAuthMiddleware,
		rateLimiter:          rateLimiter,
		username:             username,
		password:             password,
		jwtSecret:            jwtSecret,
		disabled:             disabled,
	}
}

// POST /login
// Login takes a username/password pair and returns a JWT if they match the corresponding env vars
func (a *AuthHandlers) Login(c *gin.Context) {
	var credentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	err := c.BindJSON(&credentials)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"err": "Couldn't deserialize credentials",
		})
		return
	}

	ok := a.rateLimiter.checkRateLimit(credentials.Username)
	if !ok {
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"err": "You are being rate limited",
		})
		return
	}

	if credentials.Username != a.username || credentials.Password != a.password {
		log.Printf("Failed login attempt for %s", credentials.Username)
		a.rateLimiter.increaseRateLimit(credentials.Username)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"err": "Invalid credentials",
		})
		return
	}

	log.Printf("Succesful login as %s", credentials.Username)
	a.rateLimiter.resetRateLimit(credentials.Username)

	jti := uuid.New().String()
	signedToken, err := generateAuthToken(a.jwtSecret, jti)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"err": "Failed to generate authentication token",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": signedToken,
	})
}

// GET /refresh
// Refresh returns a new JWT token (should be called after an auth check)
func (a *AuthHandlers) Refresh(c *gin.Context) {
	if a.disabled {
		// FIXME: this is a bit dirty
		// by the way do we really need stream-tokens when NO_AUTH = true?
		c.JSON(http.StatusOK, gin.H{
			"token": "no_auth",
		})
		return
	}

	jti, exists := c.Get("jti")
	if !exists {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"err": "Failed to parse token",
		})
		return
	}
	jtiStr, ok := jti.(string)
	if !ok {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"err": "Failed to parse token",
		})
		return
	}

	signedToken, err := generateAuthToken(a.jwtSecret, jtiStr)

	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"err": "Failed to generate authentication token",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": signedToken,
	})
}

// generateAuthToken makes a new signed JWT token valid ~1 month
func generateAuthToken(secret []byte, jti string) (string, error) {
	claims := Claims{
		Scope: "mikochi-user",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour * 730)),
			Issuer:    "Mikochi",
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ID:        jti,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	signedToken, err := token.SignedString(secret)
	if err != nil {
		return "", err
	}

	return signedToken, nil
}

// GET /stream-token
// StreamToken returns a new JWT token valid for a single file and for 24 hours
func (a *AuthHandlers) StreamToken(c *gin.Context) {
	jti := uuid.New().String()

	claims := Claims{
		Scope: fmt.Sprintf("mikochi-stream-%s", c.Query("target")),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour * 24)),
			Issuer:    "Mikochi",
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ID:        jti,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signedToken, err := token.SignedString(a.jwtSecret)

	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"err": "Failed to generate authentication token",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": signedToken,
	})
}

// POST /logout
// Logout invalidates the current JWT token
func (h *AuthHandlers) Logout(c *gin.Context) {
	err := h.authMiddleware.InvalidateToken(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Logged out successfully"})
}
