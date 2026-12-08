package provider

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

const (
	// DelegatedIssuer is the canonical JWT `iss` claim minted by BookRoom for delegated search.
	DelegatedIssuer = "bookroom"
	// DelegatedAudience is the canonical JWT `aud` claim expected by search providers.
	DelegatedAudience = "bookroom-search"
	// DelegatedScope is the canonical JWT `scope` claim for delegated search tokens.
	DelegatedScope = "search"

	minDelegatedSecretBytes = 16
)

var (
	errInvalidDelegatedSecret = errors.New("provider: delegated search secret must be at least 16 bytes")
	errInvalidDelegatedToken  = errors.New("provider: invalid delegated search token")
)

// DelegatedSearchClaims represents the JWT claims for a paired BookRoom delegated search token.
type DelegatedSearchClaims struct {
	Issuer    string `json:"iss"`
	Audience  string `json:"aud"`
	Subject   string `json:"sub"`
	Scope     string `json:"scope"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat,omitempty"`
	NotBefore int64  `json:"nbf,omitempty"`
	JTI       string `json:"jti"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ,omitempty"`
}

var hs256HeaderB64 = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// MintDelegatedSearchToken signs a short-lived HS256 delegated search JWT with a dedicated
// pairing secret, strict iss="bookroom", aud="bookroom-search", scope="search", sub, exp, and random jti.
func MintDelegatedSearchToken(secret []byte, sub string, ttl time.Duration) (string, DelegatedSearchClaims, error) {
	if len(secret) < minDelegatedSecretBytes {
		return "", DelegatedSearchClaims{}, errInvalidDelegatedSecret
	}
	trimmedSub := strings.TrimSpace(sub)
	if trimmedSub == "" {
		return "", DelegatedSearchClaims{}, errors.New("provider: delegated token subject is required")
	}
	if ttl <= 0 {
		return "", DelegatedSearchClaims{}, errors.New("provider: delegated token ttl must be positive")
	}

	var jtiBytes [16]byte
	if _, err := rand.Read(jtiBytes[:]); err != nil {
		return "", DelegatedSearchClaims{}, fmt.Errorf("provider: generate jti: %w", err)
	}
	now := time.Now().UTC()
	claims := DelegatedSearchClaims{
		Issuer:    DelegatedIssuer,
		Audience:  DelegatedAudience,
		Subject:   trimmedSub,
		Scope:     DelegatedScope,
		ExpiresAt: now.Add(ttl).Unix(),
		IssuedAt:  now.Unix(),
		NotBefore: now.Unix(),
		JTI:       hex.EncodeToString(jtiBytes[:]),
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", DelegatedSearchClaims{}, fmt.Errorf("provider: marshal delegated claims: %w", err)
	}
	signingInput := hs256HeaderB64 + "." + base64.RawURLEncoding.EncodeToString(payloadBytes)
	sig := signHS256(secret, signingInput)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), claims, nil
}

// VerifyDelegatedSearchToken verifies an HS256 delegated search JWT minted by MintDelegatedSearchToken.
// It rejects non-HS256 algorithms, invalid HMAC signatures, expired/not-before tokens, and
// mismatched iss/aud/scope/sub/jti claims.
func VerifyDelegatedSearchToken(secret []byte, tokenString string, now ...time.Time) (DelegatedSearchClaims, error) {
	if len(secret) < minDelegatedSecretBytes {
		return DelegatedSearchClaims{}, errInvalidDelegatedSecret
	}
	tok := strings.TrimSpace(tokenString)
	if tok == "" {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: empty token", errInvalidDelegatedToken)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: malformed JWT segments", errInvalidDelegatedToken)
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid header encoding", errInvalidDelegatedToken)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid header JSON", errInvalidDelegatedToken)
	}
	if hdr.Alg != "HS256" {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: unsupported alg %q", errInvalidDelegatedToken, hdr.Alg)
	}
	if hdr.Typ != "" && !strings.EqualFold(hdr.Typ, "JWT") {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid typ %q", errInvalidDelegatedToken, hdr.Typ)
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid signature encoding", errInvalidDelegatedToken)
	}
	expectedSig := signHS256(secret, parts[0]+"."+parts[1])
	if !hmac.Equal(sigBytes, expectedSig) {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: signature mismatch", errInvalidDelegatedToken)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid payload encoding", errInvalidDelegatedToken)
	}
	var claims DelegatedSearchClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid payload JSON", errInvalidDelegatedToken)
	}
	if claims.Issuer != DelegatedIssuer {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid iss %q", errInvalidDelegatedToken, claims.Issuer)
	}
	if claims.Audience != DelegatedAudience {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: invalid aud %q", errInvalidDelegatedToken, claims.Audience)
	}
	if !hasScope(claims.Scope, DelegatedScope) {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: missing scope %q", errInvalidDelegatedToken, DelegatedScope)
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: missing sub", errInvalidDelegatedToken)
	}
	if strings.TrimSpace(claims.JTI) == "" {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: missing jti", errInvalidDelegatedToken)
	}

	refTime := time.Now().UTC()
	if len(now) > 0 && !now[0].IsZero() {
		refTime = now[0].UTC()
	}
	nowUnix := refTime.Unix()
	if claims.ExpiresAt <= 0 || nowUnix >= claims.ExpiresAt {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: token expired", errInvalidDelegatedToken)
	}
	if claims.NotBefore > 0 && nowUnix < claims.NotBefore {
		return DelegatedSearchClaims{}, fmt.Errorf("%w: token not yet valid", errInvalidDelegatedToken)
	}
	return claims, nil
}

func signHS256(secret []byte, signingInput string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}

func hasScope(rawScope, want string) bool {
	if rawScope == want {
		return true
	}
	return slices.Contains(strings.Fields(rawScope), want)
}

// AuthMode configures the built-in authentication policy for a community provider or server.
type AuthMode string

const (
	// AuthModePublic permits unauthenticated requests to /api/* routes.
	AuthModePublic AuthMode = "public"
	// AuthModeToken requires a shared access token (`Authorization: Bearer <token>`) or delegated JWT.
	AuthModeToken AuthMode = "token"
	// AuthModeAccount verifies per-request Basic credentials or Bearer user tokens (plus optional delegated JWT).
	AuthModeAccount AuthMode = "account"
	// AuthModeDelegated requires a BookRoom-minted HS256 delegated search JWT.
	AuthModeDelegated AuthMode = "delegated"
)

// AuthConfig configures 3-mode authentication plus optional BookRoom delegated search JWT verification.
type AuthConfig struct {
	Mode            AuthMode
	AccessToken     string
	AccountVerifier func(r *http.Request, username, password string) error
	BearerVerifier  func(r *http.Request, token string) error
	DelegatedSecret []byte
}

// Validate checks that cfg is internally consistent before starting an HTTP server.
func (cfg AuthConfig) Validate() error {
	mode := cfg.Mode
	if mode == "" {
		mode = AuthModePublic
	}
	switch mode {
	case AuthModePublic:
		if len(cfg.DelegatedSecret) > 0 && len(cfg.DelegatedSecret) < minDelegatedSecretBytes {
			return errInvalidDelegatedSecret
		}
		return nil
	case AuthModeToken:
		if strings.TrimSpace(cfg.AccessToken) == "" {
			return errors.New("provider: AuthModeToken requires non-empty AccessToken")
		}
		if len(cfg.DelegatedSecret) > 0 && len(cfg.DelegatedSecret) < minDelegatedSecretBytes {
			return errInvalidDelegatedSecret
		}
		return nil
	case AuthModeAccount:
		if cfg.AccountVerifier == nil && cfg.BearerVerifier == nil {
			return errors.New("provider: AuthModeAccount requires AccountVerifier or BearerVerifier")
		}
		if len(cfg.DelegatedSecret) > 0 && len(cfg.DelegatedSecret) < minDelegatedSecretBytes {
			return errInvalidDelegatedSecret
		}
		return nil
	case AuthModeDelegated:
		if len(cfg.DelegatedSecret) < minDelegatedSecretBytes {
			return errInvalidDelegatedSecret
		}
		return nil
	default:
		return fmt.Errorf("provider: unknown AuthMode %q", cfg.Mode)
	}
}

// AuthenticateRequest enforces cfg against r, returning nil if authorized or ErrUnauthorized/error on failure.
func (cfg AuthConfig) AuthenticateRequest(r *http.Request) error {
	mode := cfg.Mode
	if mode == "" {
		mode = AuthModePublic
	}
	if mode == AuthModePublic {
		return nil
	}

	bearer, hasBearer := extractBearerToken(r)
	if len(cfg.DelegatedSecret) >= minDelegatedSecretBytes && hasBearer {
		if _, err := VerifyDelegatedSearchToken(cfg.DelegatedSecret, bearer); err == nil {
			return nil
		}
	}

	switch mode {
	case AuthModeToken:
		expected := strings.TrimSpace(cfg.AccessToken)
		if expected == "" || !hasBearer {
			return ErrUnauthorized
		}
		if subtle.ConstantTimeCompare([]byte(bearer), []byte(expected)) != 1 {
			return ErrUnauthorized
		}
		return nil
	case AuthModeAccount:
		if hasBearer && cfg.BearerVerifier != nil {
			if err := cfg.BearerVerifier(r, bearer); err == nil {
				return nil
			}
			return ErrUnauthorized
		}
		if user, pass, ok := r.BasicAuth(); ok && cfg.AccountVerifier != nil {
			if err := cfg.AccountVerifier(r, user, pass); err == nil {
				return nil
			}
			return ErrUnauthorized
		}
		return ErrUnauthorized
	case AuthModeDelegated:
		if !hasBearer {
			return ErrUnauthorized
		}
		if _, err := VerifyDelegatedSearchToken(cfg.DelegatedSecret, bearer); err != nil {
			return ErrUnauthorized
		}
		return nil
	default:
		return ErrUnauthorized
	}
}

func extractBearerToken(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return "", false
	}
	tok := strings.TrimSpace(auth[len(prefix):])
	if tok == "" {
		return "", false
	}
	return tok, true
}

// WithAuthConfig configures 3-mode auth plus optional BookRoom delegated search JWT verification.
func WithAuthConfig(cfg AuthConfig) Option {
	return func(c *config) {
		if err := cfg.Validate(); err != nil {
			c.cfgErr = err
			return
		}
		c.authFn = cfg.AuthenticateRequest
	}
}

// WithDelegatedSearchSecret configures AuthModeDelegated requiring BookRoom-minted HS256 JWTs.
func WithDelegatedSearchSecret(secret []byte) Option {
	return WithAuthConfig(AuthConfig{
		Mode:            AuthModeDelegated,
		DelegatedSecret: secret,
	})
}

// NewAuthMiddleware builds a standalone stdlib HTTP middleware enforcing cfg on /api/* paths
// (while leaving /healthz unauthenticated) and rendering RFC 9457 Problem responses on failure.
func NewAuthMiddleware(cfg AuthConfig) (func(http.Handler) http.Handler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				if err := cfg.AuthenticateRequest(r); err != nil {
					w.Header().Set("WWW-Authenticate", "Bearer")
					p := protocol.ProblemForCode(protocol.ProblemCodeUnauthorized, "unauthorized", r.URL.Path)
					protocol.WriteProblem(w, p)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}
