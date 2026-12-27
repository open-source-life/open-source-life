package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	nethttpmiddleware "github.com/oapi-codegen/nethttp-middleware"
	"github.com/open-source-life/open-source-life/contracts"
)

func LoadSwaggerSpec() (*openapi3.T, error) {
	raw, err := contracts.Files.ReadFile("openapi.yaml")
	if err != nil {
		return nil, err
	}
	return openapi3.NewLoader().LoadFromData(raw)
}

// ValidateRequests validates the checked-in HTTP contract. Authorization
// is deliberately delegated to the outer auth.Manager middleware: validating a
// cookie's presence does not authenticate its owner or enforce CSRF/origin rules.
// Install as Auth.Middleware(validatedHandler), never as a replacement for Auth.
func ValidateRequests(next http.Handler) (http.Handler, error) {
	spec, err := LoadSwaggerSpec()
	if err != nil {
		return nil, fmt.Errorf("load API contract: %w", err)
	}
	spec.Servers = nil // auth.Manager validates the exact configured Host and Origin.
	if err := spec.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("invalid API contract: %w", err)
	}
	validator := nethttpmiddleware.OapiRequestValidatorWithOptions(spec, &nethttpmiddleware.Options{
		Options:               openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
		DiscardValidatedValue: true,
		Skipper: func(r *http.Request) bool {
			// Browser authentication has its own nonce, capability and PKCE validation.
			// Streaming upload bytes are bounded and validated by the resumable media store.
			return !strings.HasPrefix(r.URL.Path, "/api/v1/") || boundedStreamingInput(r)
		},
		ErrorHandler: func(w http.ResponseWriter, message string, status int) {
			if status < 400 || status > 599 {
				status = http.StatusBadRequest
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			first := strings.SplitN(message, "\n", 2)[0]
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "invalid_request", "message": first}})
		},
	})(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && !boundedStreamingInput(r) && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		}
		validator.ServeHTTP(w, r)
	}), nil
}

// Wiki file writes, node bundle imports, peer-to-peer mesh transports, and public log endpoints enforce their own bounds and decoding.
func boundedStreamingInput(r *http.Request) bool {
	return (r.Method == http.MethodPut && r.URL.Path == "/api/v1/wiki/file") ||
		(r.Method == http.MethodPost && r.URL.Path == "/api/v1/exports/import") ||
		strings.HasPrefix(r.URL.Path, "/api/v1/mesh/") ||
		strings.HasPrefix(r.URL.Path, "/api/v1/log/")
}
