package mcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	HTTPPath = "/mcp"

	requestTimeout = 10 * time.Second
)

// RunHTTP serves MCP for one identity installed by the trusted launcher. The
// opaque bearer is valid only on this instance and before its Run deadline.
type runHTTP struct {
	tools             Tools
	host              string
	tokenDigest       [sha256.Size]byte
	expiresAt         time.Time
	budget            *ToolBudget
	budgetClosed      atomic.Bool
	dispatchTimeout   time.Duration
	requestInProgress chan struct{}
}

func NewRunHTTP(tools Tools, host string, tokenDigest [sha256.Size]byte, expiresAt time.Time, readID, writeID string, dispatchTimeout time.Duration, budget ...ToolBudget) http.Handler {
	tools.callIDs = &runCallIDs{read: readID, write: writeID}
	handler := &runHTTP{
		tools: tools, host: host, tokenDigest: tokenDigest, expiresAt: expiresAt, dispatchTimeout: dispatchTimeout,
		requestInProgress: make(chan struct{}, 1),
	}
	if len(budget) == 1 {
		handler.budget = &budget[0]
		handler.tools.replay = budget[0].Replay
	}
	return handler
}

func (handler *runHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || r.Host != handler.host || len(r.Header.Values("Origin")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if handler.budget != nil && r.URL.EscapedPath() == handler.budget.path() {
		handler.serveToolBudget(w, r)
		return
	}
	if r.URL.EscapedPath() != HTTPPath || r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !handler.authorized(r.Header) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if !acceptsMCP(r.Header.Values("Accept")) {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	select {
	case handler.requestInProgress <- struct{}{}:
		defer func() { <-handler.requestInProgress }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}

	if handler.budgetClosed.Load() {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	wire, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessageBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	request, problem := decodeRequest(wire)
	if problem != nil {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: problem})
		return
	}
	var params requestParams
	if decode(request.Params, &params) != nil {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: invalidParams()})
		return
	}
	version, ok := matchingHeaders(r.Header, request.Method, params)
	if !ok {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: &rpcError{Code: -32020, Message: "MCP routing header mismatch"}})
		return
	}
	if version != ProtocolVersion {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: unsupportedVersion()})
		return
	}
	if request.ID == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !time.Now().Before(handler.expiresAt) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	deadline := time.Now().Add(handler.dispatchTimeout)
	if handler.expiresAt.Before(deadline) {
		deadline = handler.expiresAt
	}
	ctx, stop := context.WithDeadline(r.Context(), deadline)
	defer stop()
	result, problem := handler.tools.dispatch(ctx, request.Method, params)
	status := http.StatusOK
	if problem != nil && problem.Code == -32601 {
		status = http.StatusNotFound
	}
	writeHTTPReply(w, status, reply{ID: request.ID, Result: result, Error: problem})
}

func (handler *runHTTP) authorized(headers http.Header) bool {
	return time.Now().Before(handler.expiresAt) && handler.matchesToken(headers)
}

func (handler *runHTTP) matchesToken(headers http.Header) bool {
	if len(headers.Values("Authorization")) != 1 {
		return false
	}
	token, present := strings.CutPrefix(headers.Get("Authorization"), "Bearer ")
	if !present || len(token) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], handler.tokenDigest[:]) == 1
}

func acceptsMCP(headers []string) bool {
	var jsonOK, streamOK bool
	for _, value := range headers {
		for _, item := range strings.Split(value, ",") {
			kind, params, err := mime.ParseMediaType(item)
			if err != nil {
				continue
			}
			if q, exists := params["q"]; exists {
				weight, err := strconv.ParseFloat(q, 64)
				if err != nil || !(weight > 0 && weight <= 1) {
					continue
				}
			}
			jsonOK = jsonOK || kind == "application/json"
			streamOK = streamOK || kind == "text/event-stream"
		}
	}
	return jsonOK && streamOK
}

func matchingHeaders(headers http.Header, method string, params requestParams) (string, bool) {
	var version string
	if json.Unmarshal(params.Meta[metadataPrefix+"protocolVersion"], &version) != nil || version == "" ||
		!headerMatches(headers, "Mcp-Protocol-Version", version) || !headerMatches(headers, "Mcp-Method", method) {
		return "", false
	}
	if method != "tools/call" {
		return version, len(headers.Values("Mcp-Name")) == 0
	}
	name := headers.Get("Mcp-Name")
	if strings.HasPrefix(name, "=?base64?") && strings.HasSuffix(name, "?=") {
		decoded, err := base64.StdEncoding.Strict().DecodeString(name[len("=?base64?") : len(name)-len("?=")])
		if err != nil {
			return "", false
		}
		name = string(decoded)
	}
	return version, params.Name != "" && len(headers.Values("Mcp-Name")) == 1 && name == params.Name
}

func headerMatches(headers http.Header, key, value string) bool {
	return len(headers.Values(key)) == 1 && headers.Get(key) == value
}

func writeHTTPReply(w http.ResponseWriter, status int, response reply) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(encodeReply(response))
}

// MultiRunResolver resolves an incoming bearer token's SHA-256 digest into a
// live Run-bound Tools instance and its expiry deadline.
type MultiRunResolver func(tokenDigest [sha256.Size]byte) (Tools, time.Time, http.Handler, bool)

type multiRunHTTP struct {
	host            string
	resolve         MultiRunResolver
	dispatchTimeout time.Duration
	sem             chan struct{}
}

func NewMultiRunHTTP(host string, resolve MultiRunResolver, dispatchTimeout time.Duration) http.Handler {
	return &multiRunHTTP{
		host:            host,
		resolve:         resolve,
		dispatchTimeout: dispatchTimeout,
		sem:             make(chan struct{}, 32),
	}
}

func (handler *multiRunHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || r.Host != handler.host || len(r.Header.Values("Origin")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	path := r.URL.EscapedPath()
	if (path != HTTPPath && path != ToolBudgetPath && path != ReplayBudgetPath) || r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if len(r.Header.Values("Authorization")) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	token, present := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !present || len(token) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	digest := sha256.Sum256([]byte(token))
	tools, expiresAt, bounded, ok := handler.resolve(digest)
	if !ok || bounded == nil && !time.Now().Before(expiresAt) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	select {
	case handler.sem <- struct{}{}:
		defer func() { <-handler.sem }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}

	if bounded != nil {
		bounded.ServeHTTP(w, r)
		return
	}
	if r.URL.EscapedPath() != HTTPPath {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if !acceptsMCP(r.Header.Values("Accept")) {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}

	wire, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessageBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	request, problem := decodeRequest(wire)
	if problem != nil {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: problem})
		return
	}
	var params requestParams
	if decode(request.Params, &params) != nil {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: invalidParams()})
		return
	}
	version, ok := matchingHeaders(r.Header, request.Method, params)
	if !ok {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: &rpcError{Code: -32020, Message: "MCP routing header mismatch"}})
		return
	}
	if version != ProtocolVersion {
		writeHTTPReply(w, http.StatusBadRequest, reply{ID: request.ID, Error: unsupportedVersion()})
		return
	}
	if request.ID == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	deadline := time.Now().Add(handler.dispatchTimeout)
	if expiresAt.Before(deadline) {
		deadline = expiresAt
	}
	ctx, stop := context.WithDeadline(r.Context(), deadline)
	defer stop()
	result, problem := tools.dispatch(ctx, request.Method, params)
	status := http.StatusOK
	if problem != nil && problem.Code == -32601 {
		status = http.StatusNotFound
	}
	writeHTTPReply(w, status, reply{ID: request.ID, Result: result, Error: problem})
}
