package ibanchecker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// recorded is what the fake server saw.
type recorded struct {
	method string
	path   string
	body   string
	header http.Header
}

// newServer replays status and body, and records every request.
func newServer(t *testing.T, status int, body any) (*Client, *[]recorded) {
	t.Helper()

	var payload string
	switch b := body.(type) {
	case string:
		payload = b
	default:
		encoded, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("encoding the canned body: %v", err)
		}
		payload = string(encoded)
	}

	calls := make([]recorded, 0, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, _ := io.ReadAll(r.Body)
		calls = append(calls, recorded{method: r.Method, path: r.URL.EscapedPath(), body: string(read), header: r.Header.Clone()})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, payload)
	}))
	t.Cleanup(srv.Close)

	return New("", WithBaseURL(srv.URL)), &calls
}

func last(t *testing.T, calls *[]recorded) recorded {
	t.Helper()
	if len(*calls) == 0 {
		t.Fatal("the client made no request")
	}
	return (*calls)[len(*calls)-1]
}

func TestValidateReturnsAPopulatedResult(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{
		"valid":        true,
		"iban":         "DE89370400440532013000",
		"formatted":    "DE89 3704 0044 0532 0130 00",
		"country":      "DE",
		"country_name": "Germany",
		"bank_name":    "Commerzbank AG Cologne",
		"bic":          "COBADEFFXXX",
		"bank_city":    "Köln",
		"bank_logo": map[string]any{
			"on_light":                 "https://logos.ibanchecker.cash/logos/COBADEFF-dark.svg",
			"on_dark":                  "https://logos.ibanchecker.cash/logos/COBADEFF-light.svg",
			"dark_needs_light_backing": false,
			"format":                   "svg",
		},
		"sepa":                 true,
		"national_check_valid": true,
	})

	result, err := client.Validate(context.Background(), "DE89 3704 0044 0532 0130 00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.Valid {
		t.Error("Valid should be true")
	}
	if result.CountryName != "Germany" {
		t.Errorf("CountryName = %q", result.CountryName)
	}
	if result.BIC != "COBADEFFXXX" {
		t.Errorf("BIC = %q", result.BIC)
	}
	if result.BankCity != "Köln" {
		t.Errorf("BankCity = %q", result.BankCity)
	}
	if result.BankLogo == nil || result.BankLogo.OnDark != "https://logos.ibanchecker.cash/logos/COBADEFF-light.svg" || result.BankLogo.Format != "svg" {
		t.Errorf("BankLogo = %+v", result.BankLogo)
	}
	if result.SEPA == nil || !*result.SEPA {
		t.Errorf("SEPA = %v, want a pointer to true", result.SEPA)
	}
	if result.NationalCheckValid == nil || !*result.NationalCheckValid {
		t.Errorf("NationalCheckValid = %v, want a pointer to true", result.NationalCheckValid)
	}
	if result.Raw["iban"] != "DE89370400440532013000" {
		t.Errorf("Raw did not keep the body: %v", result.Raw)
	}

	call := last(t, calls)
	if call.method != http.MethodPost {
		t.Errorf("method = %s", call.method)
	}
	if call.path != "/validate" {
		t.Errorf("path = %s", call.path)
	}
	if call.body != `{"iban":"DE89 3704 0044 0532 0130 00"}` {
		t.Errorf("body = %s", call.body)
	}
	if got := call.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestAMalformedIBANIsAResultNotAnError(t *testing.T) {
	client, _ := newServer(t, 200, map[string]any{
		"valid":      false,
		"iban":       "XX00",
		"country":    "XX",
		"error":      `"XX" is not a recognized IBAN country code.`,
		"error_code": "INVALID_COUNTRY",
	})

	result, err := client.Validate(context.Background(), "XX00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Valid {
		t.Error("Valid should be false")
	}
	if result.ErrorCode != "INVALID_COUNTRY" {
		t.Errorf("ErrorCode = %q", result.ErrorCode)
	}
	if result.NationalCheckValid != nil {
		t.Errorf("NationalCheckValid should stay nil when the API omits it, got %v", *result.NationalCheckValid)
	}
	if result.BankName != "" {
		t.Errorf("BankName = %q", result.BankName)
	}
}

func TestANationalCheckOfFalseIsNotAbsent(t *testing.T) {
	client, _ := newServer(t, 200, map[string]any{
		"valid": true, "iban": "DE84100100100532013000", "national_check_valid": false,
	})

	result, err := client.Validate(context.Background(), "DE84100100100532013000")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NationalCheckValid == nil {
		t.Fatal("NationalCheckValid should be a pointer to false, not nil")
	}
	if *result.NationalCheckValid {
		t.Error("NationalCheckValid should be false")
	}
}

func TestAPIKeyBecomesABearerHeaderAndIsOmittedWithoutOne(t *testing.T) {
	withKey, calls := newServer(t, 200, map[string]any{"valid": true, "iban": "DE89"})
	withKey.apiKey = "iban_test_key"
	if _, err := withKey.Validate(context.Background(), "DE89"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := last(t, calls).header.Get("Authorization"); got != "Bearer iban_test_key" {
		t.Errorf("Authorization = %q", got)
	}

	withoutKey, calls2 := newServer(t, 200, map[string]any{"valid": true, "iban": "DE89"})
	if _, err := withoutKey.Validate(context.Background(), "DE89"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, present := last(t, calls2).header["Authorization"]; present {
		t.Error("Authorization should be absent without an API key")
	}
}

func TestTheUserAgentCarriesTheClientVersion(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{"valid": true, "iban": "DE89"})
	if _, err := client.Validate(context.Background(), "DE89"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := last(t, calls).header.Get("User-Agent"), "ibanchecker-go/"+Version; got != want {
		t.Errorf("User-Agent = %q, want %q", got, want)
	}
}

func TestValidateBulkKeepsInputOrderAndCounts(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{
		"count": 2, "valid_count": 1, "invalid_count": 1,
		"results": []any{
			map[string]any{"valid": true, "iban": "DE89370400440532013000"},
			map[string]any{"valid": false, "iban": "XX00"},
		},
	})

	batch, err := client.ValidateBulk(context.Background(), []string{"DE89370400440532013000", "XX00"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if batch.Count != 2 || batch.ValidCount != 1 || batch.InvalidCount != 1 {
		t.Errorf("counts = %d/%d/%d", batch.Count, batch.ValidCount, batch.InvalidCount)
	}
	if len(batch.Results) != 2 {
		t.Fatalf("len(Results) = %d", len(batch.Results))
	}
	if batch.Results[0].IBAN != "DE89370400440532013000" || batch.Results[1].IBAN != "XX00" {
		t.Errorf("input order not preserved: %q, %q", batch.Results[0].IBAN, batch.Results[1].IBAN)
	}
	if batch.Results[0].Raw["iban"] != "DE89370400440532013000" {
		t.Error("nested results should keep their own Raw")
	}
	if body := last(t, calls).body; body != `{"ibans":["DE89370400440532013000","XX00"]}` {
		t.Errorf("body = %s", body)
	}
}

func TestValidateBulkSendsAnEmptyArrayNotNull(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{"count": 0, "results": []any{}})
	if _, err := client.ValidateBulk(context.Background(), nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body := last(t, calls).body; body != `{"ibans":[]}` {
		t.Errorf("body = %s, want an empty array", body)
	}
}

func TestExtractReadsIBANsOutOfText(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{
		"count": 1, "valid_count": 1, "invalid_count": 0,
		"results": []any{map[string]any{
			"valid": true, "iban": "DE89370400440532013000", "bank_name": "Commerzbank AG Cologne",
		}},
	})

	batch, err := client.Extract(context.Background(), "Please wire to DE89 3704 0044 0532 0130 00 by Friday.")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(batch.Results) != 1 || batch.Results[0].BankName != "Commerzbank AG Cologne" {
		t.Errorf("results = %+v", batch.Results)
	}
	if path := last(t, calls).path; path != "/extract" {
		t.Errorf("path = %s", path)
	}
}

func TestCountryFormatParsesBbanFields(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{
		"country_code": "DE", "country_name": "Germany", "length": 22,
		"sepa": true, "swift": true, "example": "DE89370400440532013000",
		"bban_fields": []any{
			map[string]any{"label": "BLZ", "length": 8, "type": "numeric", "description": "8-digit Bankleitzahl"},
			map[string]any{"label": "Account No.", "length": 10, "type": "numeric"},
		},
	})

	spec, err := client.CountryFormat(context.Background(), "DE")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec.Length != 22 {
		t.Errorf("Length = %d", spec.Length)
	}
	if spec.SEPA == nil || !*spec.SEPA {
		t.Error("SEPA should be a pointer to true")
	}
	if len(spec.BbanFields) != 2 {
		t.Fatalf("len(BbanFields) = %d", len(spec.BbanFields))
	}
	if spec.BbanFields[0].Label != "BLZ" || spec.BbanFields[0].Length != 8 {
		t.Errorf("first field = %+v", spec.BbanFields[0])
	}
	if spec.BbanFields[1].Description != "" {
		t.Errorf("Description = %q, want empty", spec.BbanFields[1].Description)
	}

	call := last(t, calls)
	if call.method != http.MethodGet {
		t.Errorf("method = %s", call.method)
	}
	if call.path != "/formats/de" {
		t.Errorf("path = %s, want the country code lowercased", call.path)
	}
	if call.body != "" {
		t.Errorf("GET should send no body, got %q", call.body)
	}
}

func TestLookupBICUppercasesThePath(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{
		"bic": "DEUTDEFFXXX", "bic8": "DEUTDEFF",
		"bank_name": "Deutsche Bank AG Frankfurt", "city": "FRANKFURT AM MAIN",
		"sepa": true, "status": "active",
	})

	bank, err := client.LookupBIC(context.Background(), "deutdeff")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if bank.BankName != "Deutsche Bank AG Frankfurt" || bank.BIC8 != "DEUTDEFF" || bank.Status != "active" {
		t.Errorf("bank = %+v", bank)
	}
	if path := last(t, calls).path; path != "/swift/DEUTDEFF" {
		t.Errorf("path = %s", path)
	}
}

func TestPathSegmentsAreEscaped(t *testing.T) {
	client, calls := newServer(t, 200, map[string]any{"bic": "X"})
	if _, err := client.LookupBIC(context.Background(), "de/../admin"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if path := last(t, calls).path; path != "/swift/DE%2F..%2FADMIN" {
		t.Errorf("path = %s, want the separators escaped", path)
	}
}

func TestErrorStatusesMapToSentinels(t *testing.T) {
	cases := map[int]error{
		400: ErrBadRequest,
		401: ErrAuthentication,
		403: ErrAPI,
		404: ErrNotFound,
		429: ErrRateLimit,
		500: ErrAPI,
		503: ErrAPI,
	}

	for status, want := range cases {
		client, _ := newServer(t, status, map[string]any{"error": "nope", "error_code": "SOME_CODE"})

		_, err := client.LookupBIC(context.Background(), "ZZZZZZZZ")
		if err == nil {
			t.Fatalf("HTTP %d: expected an error", status)
		}
		if !errors.Is(err, want) {
			t.Errorf("HTTP %d: errors.Is did not match the sentinel, got %v", status, err)
		}

		var apiErr *Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("HTTP %d: errors.As should yield *Error", status)
		}
		if apiErr.Status != status {
			t.Errorf("HTTP %d: Status = %d", status, apiErr.Status)
		}
		if apiErr.Code != "SOME_CODE" {
			t.Errorf("HTTP %d: Code = %q", status, apiErr.Code)
		}
		if apiErr.Message != "nope" {
			t.Errorf("HTTP %d: Message = %q", status, apiErr.Message)
		}
		if apiErr.Response["error_code"] != "SOME_CODE" {
			t.Errorf("HTTP %d: Response not kept: %v", status, apiErr.Response)
		}
		if !strings.Contains(apiErr.Error(), "nope") {
			t.Errorf("HTTP %d: Error() = %q", status, apiErr.Error())
		}
	}
}

func TestAnErrorStatusWithoutAJSONBodyStillCarriesTheStatus(t *testing.T) {
	client, _ := newServer(t, 502, "<html>bad gateway</html>")

	_, err := client.Validate(context.Background(), "DE89")
	if !errors.Is(err, ErrAPI) {
		t.Fatalf("want ErrAPI, got %v", err)
	}

	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatal("want *Error")
	}
	if apiErr.Status != 502 || apiErr.Message != "HTTP 502" || apiErr.Code != "" || apiErr.Response != nil {
		t.Errorf("apiErr = %+v", apiErr)
	}
}

func TestANonJSONBodyOnASuccessfulStatusIsAnError(t *testing.T) {
	client, _ := newServer(t, 200, "<html>maintenance</html>")

	_, err := client.Validate(context.Background(), "DE89")
	if !errors.Is(err, ErrAPI) {
		t.Fatalf("want ErrAPI, got %v", err)
	}
	if !strings.Contains(err.Error(), "not a JSON object") {
		t.Errorf("Error() = %q", err.Error())
	}
}

func TestAnEmptyBodyOnASuccessfulStatusIsAnError(t *testing.T) {
	client, _ := newServer(t, 200, "")

	_, err := client.Validate(context.Background(), "DE89")
	if !errors.Is(err, ErrAPI) {
		t.Fatalf("want ErrAPI, got %v", err)
	}
	if !strings.Contains(err.Error(), "empty body") {
		t.Errorf("Error() = %q", err.Error())
	}
}

func TestBaseURLOverrideDropsATrailingSlash(t *testing.T) {
	client := New("", WithBaseURL("https://example.test/v1/"))
	if client.baseURL != "https://example.test/v1" {
		t.Errorf("baseURL = %q", client.baseURL)
	}
}

func TestAFailedRequestIsATransportError(t *testing.T) {
	// Reserved for documentation by RFC 2606, so it resolves nowhere.
	client := New("", WithBaseURL("https://ibanchecker.invalid/api/v1"))

	_, err := client.CountryFormat(context.Background(), "de")
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("want ErrTransport, got %v", err)
	}
}

func TestARedirectIsRefusedWithTheTargetNamed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What the real endpoint answers a GET, which is what net/http would
		// downgrade this POST to on a 301.
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	t.Cleanup(target.Close)

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	t.Cleanup(redirector.Close)

	client := New("", WithBaseURL(redirector.URL))

	_, err := client.Validate(context.Background(), "DE89370400440532013000")
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("want ErrTransport, got %v", err)
	}
	if !strings.Contains(err.Error(), "refusing to follow the redirect") {
		t.Errorf("Error() = %q, want the refusal stated", err.Error())
	}
	if !strings.Contains(err.Error(), target.URL) {
		t.Errorf("Error() = %q, want the redirect target named", err.Error())
	}
}

func TestACancelledContextStopsTheRequest(t *testing.T) {
	client, _ := newServer(t, 200, map[string]any{"valid": true, "iban": "DE89"})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.Validate(ctx, "DE89")
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("want ErrTransport, got %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		// The transport error wraps only the sentinel, so the cause is in the
		// message rather than the chain. Assert on that instead.
		if !strings.Contains(err.Error(), "context canceled") {
			t.Errorf("Error() = %q, want the cancellation named", err.Error())
		}
	}
}

func TestABankWithoutALogoHasANilBankLogo(t *testing.T) {
	client, _ := newServer(t, 200, map[string]any{
		"valid":     true,
		"iban":      "TR330006100519786457841326",
		"bank_logo": nil,
	})
	result, err := client.Validate(context.Background(), "TR330006100519786457841326")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.BankLogo != nil {
		t.Errorf("BankLogo = %+v, want nil", result.BankLogo)
	}
}

const mergedBody = `{
	"valid": true,
	"iban": "ES0200750418150200051332",
	"payment_check": {
		"bank_status": "merged",
		"bank_code_withdrawn": false,
		"warnings": [{
			"code": "BANK_MERGED",
			"message": "Banco Popular was absorbed by Banco Santander.",
			"successor": "Banco Santander",
			"source": "https://www.santander.com/"
		}]
	},
	"schemes": {"sct": null, "sct_inst": null, "sdd_core": null, "sdd_b2b": null, "vop": null}
}`

func TestPaymentCheckAndSchemesAreTyped(t *testing.T) {
	client, _ := newServer(t, 200, mergedBody)
	result, err := client.Validate(context.Background(), "ES02")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	check := result.PaymentCheck
	if check == nil || check.BankStatus != "merged" || check.BankCodeWithdrawn == nil || *check.BankCodeWithdrawn {
		t.Fatalf("PaymentCheck = %+v", check)
	}
	want := PaymentWarning{
		Code:      "BANK_MERGED",
		Message:   "Banco Popular was absorbed by Banco Santander.",
		Successor: "Banco Santander",
		Source:    "https://www.santander.com/",
	}
	if len(check.Warnings) != 1 || check.Warnings[0] != want {
		t.Errorf("Warnings = %+v, want %+v", check.Warnings, want)
	}
	if result.Schemes == nil || result.Schemes.SCT != nil {
		t.Errorf("Schemes = %+v, want five unknown flags", result.Schemes)
	}

	client, _ = newServer(t, 200, `{"valid": true, "iban": "X", "schemes": {"sct": true, "sct_inst": false}}`)
	result, err = client.Validate(context.Background(), "X")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := result.Schemes
	if s.SCT == nil || !*s.SCT || s.SCTInst == nil || *s.SCTInst || s.VOP != nil {
		t.Errorf("Schemes = %+v, want true, false and unknown kept apart", s)
	}
}

func TestPaymentFieldsAreNilBelowTheirPlan(t *testing.T) {
	for _, body := range []string{
		`{"valid": true, "iban": "X"}`,
		`{"valid": true, "iban": "X", "payment_check": null, "schemes": null}`,
	} {
		client, _ := newServer(t, 200, body)
		result, err := client.Validate(context.Background(), "X")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.PaymentCheck != nil || result.Schemes != nil {
			t.Errorf("%s: PaymentCheck = %+v, Schemes = %+v, want nil", body, result.PaymentCheck, result.Schemes)
		}
	}
}

func TestBulkSendsAnIdempotencyKeyOnlyWhenGiven(t *testing.T) {
	client, calls := newServer(t, 200, `{"count": 1, "valid_count": 1, "invalid_count": 0, "results": [`+mergedBody+`]}`)
	const key = "0f8fad5b-d9cb-469f-a165-70867728950e"
	batch, err := client.ValidateBulkIdempotent(context.Background(), []string{"ES02"}, key)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := last(t, calls).header.Get("Idempotency-Key"); got != key {
		t.Errorf("Idempotency-Key = %q, want %q", got, key)
	}
	if batch.Results[0].PaymentCheck == nil {
		t.Error("the bulk result lost its payment check")
	}

	if _, err := client.ValidateBulk(context.Background(), []string{"ES02"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, sent := last(t, calls).header["Idempotency-Key"]; sent {
		t.Error("ValidateBulk sent an Idempotency-Key")
	}
}

func TestPaymentQRReturnsTheImageUntouched(t *testing.T) {
	image := "\x89PNG\r\n\x1a\n\x00\xff"
	client, calls := newServer(t, 200, image)
	got, err := client.PaymentQR(context.Background(), PaymentQRInput{
		IBAN:                "DE89370400440532013000",
		Name:                "Example GmbH",
		Amount:              "49.90",
		StructuredReference: "RF18539007547034",
		Format:              "png",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != image {
		t.Errorf("image = %q, want %q", got, image)
	}
	call := last(t, calls)
	if call.method != http.MethodPost || call.path != "/qr" {
		t.Errorf("called %s %s, want POST /qr", call.method, call.path)
	}
	want := `{"iban":"DE89370400440532013000","name":"Example GmbH","amount":"49.90","structured_reference":"RF18539007547034","format":"png"}`
	if call.body != want {
		t.Errorf("body = %s, want %s", call.body, want)
	}
}

func TestARefusedQRFieldIsNamed(t *testing.T) {
	client, _ := newServer(t, 400, `{"error": "Too large.", "error_code": "INVALID_QR_FIELD", "field": "amount"}`)
	image, err := client.PaymentQR(context.Background(), PaymentQRInput{IBAN: "DE89370400440532013000", Name: "Example GmbH", Amount: "1000000000000"})
	var apiErr *Error
	if !errors.Is(err, ErrBadRequest) || !errors.As(err, &apiErr) {
		t.Fatalf("want ErrBadRequest, got %v", err)
	}
	if apiErr.Code != "INVALID_QR_FIELD" || apiErr.Response["field"] != "amount" || image != nil {
		t.Errorf("Code = %q, field = %v, image = %q", apiErr.Code, apiErr.Response["field"], image)
	}
}

func TestLookupBICCarriesTheRegisterFields(t *testing.T) {
	client, _ := newServer(t, 200, `{
		"bic": "HYVEDEMM", "address": "Arabellastraße 12", "postal_code": "81925",
		"schemes": {"sct": true, "sct_inst": true, "sdd_core": true, "sdd_b2b": true, "vop": true},
		"lei": "2ZCNRR8UK83OBTEK2170", "lei_lapsed_since": null,
		"registered_office": {"address": "Arabellastr. 12, 81925 München", "postal_code": "81925", "city": "München", "country_code": "DE", "source": "gleif"},
		"parent_company": {"name": "UniCredit S.p.A.", "legal_name": null, "country_code": "IT", "country_name": "Italy", "lei": "549300TRUWO2CD2G5692"}
	}`)
	bank, err := client.LookupBIC(context.Background(), "HYVEDEMM")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if bank.Schemes == nil || bank.Schemes.VOP == nil || !*bank.Schemes.VOP {
		t.Errorf("Schemes = %+v", bank.Schemes)
	}
	if bank.PostalCode != "81925" || bank.LEI != "2ZCNRR8UK83OBTEK2170" || bank.LEILapsedSince != "" {
		t.Errorf("PostalCode = %q, LEI = %q, LEILapsedSince = %q", bank.PostalCode, bank.LEI, bank.LEILapsedSince)
	}
	if bank.RegisteredOffice == nil || bank.RegisteredOffice.City != "München" {
		t.Errorf("RegisteredOffice = %+v", bank.RegisteredOffice)
	}
	if bank.ParentCompany == nil || bank.ParentCompany.Name != "UniCredit S.p.A." {
		t.Errorf("ParentCompany = %+v", bank.ParentCompany)
	}
}
