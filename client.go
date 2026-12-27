// Package ibanchecker is the official Go client for the ibanchecker.cash IBAN
// validation API.
//
// Validate IBANs across 92 countries, one at a time or up to 10,000 in one
// request, extract IBANs from free text, look up country format
// specifications, resolve SWIFT/BIC codes and draw payment QR codes.
//
// Every method except CountryFormat needs an API key, LookupBIC included;
// without one the API answers HTTP 401, returned as ErrAuthentication. A free
// key covers 100 requests a month and arrives by email in seconds; request it
// at https://ibanchecker.cash/api-docs, and see https://ibanchecker.cash/pricing
// for paid plans.
//
// What a key can call follows its plan. A free key covers Validate only;
// ValidateBulk, LookupBIC and PaymentQR need the Basic plan or above (Basic,
// Starter, Growth, Enterprise), and Extract the Growth plan or above (Growth,
// Enterprise). A key whose email address has a verified account at
// https://ibanchecker.cash/dashboard can try the methods its plan lacks:
// ValidateBulk with up to 10 IBANs per call, LookupBIC, PaymentQR, and Extract
// with up to 5,000 characters per call. Outside the trial, a call the key's plan does not
// include gets HTTP 403 with the code "PLAN_REQUIRED"; this client has no
// sentinel for 403, so the *Error unwraps to ErrAPI.
//
// Validate, LookupBIC and PaymentQR count one request against the monthly quota,
// ValidateBulk one per IBAN in the call, and Extract one per IBAN found (at
// least one per call). All keys of the same email address share that quota.
// CountryFormat works without a key; it is limited to 100 requests an hour per
// IP, with or without one.
//
//	client := ibanchecker.New(os.Getenv("IBANCHECKER_API_KEY"))
//
//	result, err := client.Validate(context.Background(), "DE89 3704 0044 0532 0130 00")
//	if err != nil {
//		log.Fatal(err)
//	}
//	if result.Valid {
//		fmt.Println(result.BankName, result.BIC)
//	}
//
// A malformed IBAN is not an error: Validate returns a ValidationResult with
// Valid false and an Error plus ErrorCode explaining why. Errors are returned
// for bad requests (HTTP 400, an empty IBAN included), unknown country codes
// and BICs (404), and authentication, plan, quota, rate-limit, server-side and
// transport problems.
package ibanchecker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Version goes out in the User-Agent header.
const Version = "0.3.0"

// DefaultBaseURL is the production API.
const DefaultBaseURL = "https://ibanchecker.cash/api/v1"

// Client talks to the ibanchecker.cash API. The zero value is not usable; call
// New. A Client is safe for concurrent use by multiple goroutines.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL points the client at a different host. Any trailing slash is
// trimmed.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(baseURL, "/") }
}

// WithHTTPClient replaces the HTTP client, which is how an application routes
// these calls through its own stack, and how the tests run against an
// httptest server. It also overrides WithTimeout and the redirect policy
// below, so set both on the client you pass in.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.httpClient = hc }
}

// WithTimeout sets the timeout on the default HTTP client.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.httpClient.Timeout = d }
}

// New returns a Client. Every method except CountryFormat needs an API key.
// An empty apiKey is accepted, but then only CountryFormat succeeds. That
// method is limited to 100 requests an hour per IP, with or without a key.
func New(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:  apiKey,
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: refuseRedirect,
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// refuseRedirect stops rather than follows, and says where the redirect led.
//
// Following would be worse than it sounds. net/http turns a POST into a GET on
// a 301, which is what the RFC asks for, so an http base URL would silently
// reach the https endpoint as a GET and come back 405 Method Not Allowed, with
// nothing in the message to explain it. And a redirect to another host is how
// an API key travels somewhere it was never meant to go.
func refuseRedirect(req *http.Request, _ []*http.Request) error {
	return fmt.Errorf("refusing to follow the redirect to %s: set the base URL to that address (the API is https, and an http base URL redirects)", req.URL)
}

// Validate validates a single IBAN. Any key can call it, the free one
// included, and each call counts one request.
//
// A malformed IBAN is not an error: the result comes back with Valid false and
// an Error plus ErrorCode explaining why.
func (c *Client) Validate(ctx context.Context, iban string) (*ValidationResult, error) {
	var out ValidationResult
	err := c.request(ctx, http.MethodPost, "/validate", map[string]any{"iban": iban}, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ValidateBulk validates a list of IBANs in one request. Results come back in
// the same order as the input.
//
// One call takes 500 IBANs on the Basic plan, 2,500 on Starter and 10,000 on
// Growth and Enterprise; a key with a verified account can try it with up to
// 10. Over that the API answers HTTP 400 with the code "TOO_MANY_IBANS". Each
// IBAN in the call counts one request.
func (c *Client) ValidateBulk(ctx context.Context, ibans []string) (*BatchResult, error) {
	return c.ValidateBulkIdempotent(ctx, ibans, "")
}

// ValidateBulkIdempotent is ValidateBulk with an idempotency key, which makes a
// retry safe: the same key with the same list is answered again within 24 hours
// without using more requests. The key is 16 to 128 visible ASCII characters, a
// UUID for example. An empty key sends none.
func (c *Client) ValidateBulkIdempotent(ctx context.Context, ibans []string, idempotencyKey string) (*BatchResult, error) {
	if ibans == nil {
		ibans = []string{}
	}
	var header http.Header
	if idempotencyKey != "" {
		header = http.Header{"Idempotency-Key": {idempotencyKey}}
	}
	var out BatchResult
	err := c.request(ctx, http.MethodPost, "/validate/bulk", map[string]any{"ibans": ibans}, header, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// PaymentQRInput is what a payment QR code carries. IBAN and Name are required.
type PaymentQRInput struct {
	// IBAN is a SEPA account.
	IBAN string `json:"iban"`
	// Name is the beneficiary, up to 70 characters.
	Name string `json:"name"`
	// Amount is in euros, 0.01 to 999999999.99, written as "49.90".
	Amount string `json:"amount,omitempty"`
	// Reference is free text, up to 140 characters.
	Reference string `json:"reference,omitempty"`
	// StructuredReference is an ISO 11649 reference (RF...), instead of
	// Reference.
	StructuredReference string `json:"structured_reference,omitempty"`
	// BIC is needed for an account outside the EEA whose bank the API does not
	// hold.
	BIC string `json:"bic,omitempty"`
	// Purpose is a purpose code of up to four characters.
	Purpose string `json:"purpose,omitempty"`
	// Info is a note to the payer, up to 70 characters.
	Info string `json:"info,omitempty"`
	// Format is "svg" or "png"; empty means "svg".
	Format string `json:"format,omitempty"`
	// Size is the width in pixels, 128 to 2048; zero means 512.
	Size int `json:"size,omitempty"`
}

// PaymentQR draws the EPC payment QR code (GiroCode) for a SEPA account and
// returns the image itself, an SVG or a PNG.
//
// It needs a key on the Basic plan or above, or a verified account for the
// trial. Each call counts one request; a refused field comes back as
// ErrBadRequest with the code "INVALID_QR_FIELD" and counts none. Nothing is
// stored.
func (c *Client) PaymentQR(ctx context.Context, input PaymentQRInput) ([]byte, error) {
	header := http.Header{"Accept": {"image/svg+xml, image/png, application/json"}}
	_, raw, err := c.send(ctx, http.MethodPost, "/qr", input, header)
	return raw, err
}

// Extract scans free text (emails, invoices) for IBAN-shaped strings and
// validates each candidate. Up to 50,000 characters per request.
//
// It needs a key on the Growth plan or above; a key with a verified account can
// try it with up to 5,000 characters per call, and over that the API answers
// HTTP 400 with the code "TEXT_TOO_LONG". Each IBAN found counts one request,
// and a call counts at least one.
func (c *Client) Extract(ctx context.Context, text string) (*BatchResult, error) {
	var out BatchResult
	err := c.request(ctx, http.MethodPost, "/extract", map[string]any{"text": text}, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CountryFormat returns the IBAN format specification for an ISO 3166-1
// alpha-2 country code, for example "DE".
//
// It is the only method that works without a key. It is limited to 100 requests
// an hour per IP, with or without one; beyond that the API answers HTTP 429
// with the code "RATE_LIMIT_EXCEEDED", returned as ErrRateLimit.
func (c *Client) CountryFormat(ctx context.Context, country string) (*FormatSpec, error) {
	var out FormatSpec
	path := "/formats/" + url.PathEscape(strings.ToLower(country))
	err := c.request(ctx, http.MethodGet, path, nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// LookupBIC resolves an 8 or 11 character ISO 9362 BIC to a bank record.
//
// It needs an API key: without one the API answers HTTP 401, returned as
// ErrAuthentication. The key needs the Basic plan or above, or a verified
// account for the trial; otherwise the API answers HTTP 403 with the code
// "PLAN_REQUIRED", returned as an *Error that unwraps to ErrAPI. Each call
// counts one request.
func (c *Client) LookupBIC(ctx context.Context, bic string) (*BankRecord, error) {
	var out BankRecord
	path := "/swift/" + url.PathEscape(strings.ToUpper(bic))
	err := c.request(ctx, http.MethodGet, path, nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) request(ctx context.Context, method, path string, payload any, header http.Header, out any) error {
	status, raw, err := c.send(ctx, method, path, payload, header)
	if err != nil {
		return err
	}

	decoded := decodeObject(raw)
	if decoded == nil {
		message := "the API returned a body that is not a JSON object"
		if len(bytes.TrimSpace(raw)) == 0 {
			message = "the API returned an empty body"
		}
		return &Error{Status: status, Message: message, kind: ErrAPI}
	}

	if err := json.Unmarshal(raw, out); err != nil {
		return &Error{Status: status, Message: "could not decode the response: " + err.Error(), Response: decoded, kind: ErrAPI}
	}
	return nil
}

// decodeObject returns nil when raw is empty or not a JSON object.
func decodeObject(raw []byte) map[string]any {
	var decoded map[string]any
	if json.Unmarshal(raw, &decoded) != nil {
		return nil
	}
	return decoded
}

// send returns the status and the untouched body of an answer below 400, and an
// *Error for everything else.
func (c *Client) send(ctx context.Context, method, path string, payload any, header http.Header) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, &Error{Message: "could not encode the request body: " + err.Error(), kind: ErrAPI}
		}
		body = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, nil, &Error{Message: "could not build the request: " + err.Error(), kind: ErrTransport}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ibanchecker-go/"+Version)
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, values := range header {
		req.Header[name] = values
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, &Error{Message: fmt.Sprintf("request to %s failed: %s", c.baseURL+path, err), kind: ErrTransport}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, &Error{Status: resp.StatusCode, Message: "could not read the response body: " + err.Error(), kind: ErrTransport}
	}

	if resp.StatusCode >= 400 {
		return 0, nil, apiError(resp.StatusCode, decodeObject(raw))
	}
	return resp.StatusCode, raw, nil
}

func apiError(status int, decoded map[string]any) *Error {
	e := &Error{Status: status, Response: decoded, Message: fmt.Sprintf("HTTP %d", status)}

	if message, ok := decoded["error"].(string); ok && message != "" {
		e.Message = message
	}
	if code, ok := decoded["error_code"].(string); ok {
		e.Code = code
	}

	switch status {
	case http.StatusBadRequest:
		e.kind = ErrBadRequest
	case http.StatusUnauthorized:
		e.kind = ErrAuthentication
	case http.StatusNotFound:
		e.kind = ErrNotFound
	case http.StatusTooManyRequests:
		e.kind = ErrRateLimit
	default:
		e.kind = ErrAPI
	}
	return e
}
