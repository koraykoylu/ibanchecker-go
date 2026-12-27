# ibanchecker-go

Official Go client for the [ibanchecker.cash](https://ibanchecker.cash) IBAN validation API.

Validate IBANs across 92 countries, one at a time or up to 10,000 in one request, see what to read before you pay an account, extract IBANs from free text, look up country format specifications, resolve SWIFT/BIC codes, and draw payment QR codes. No IBAN data is stored or logged; all validation runs in memory at the edge.

[![Go Reference](https://pkg.go.dev/badge/github.com/koraykoylu/ibanchecker-go.svg)](https://pkg.go.dev/github.com/koraykoylu/ibanchecker-go)

## Install

```bash
go get github.com/koraykoylu/ibanchecker-go
```

Requires Go 1.21 or newer. There are no dependencies: the client is built on `net/http` and `encoding/json` from the standard library.

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	ibanchecker "github.com/koraykoylu/ibanchecker-go"
)

func main() {
	// Every method except CountryFormat needs an API key.
	client := ibanchecker.New(os.Getenv("IBANCHECKER_API_KEY"))

	result, err := client.Validate(context.Background(), "DE89 3704 0044 0532 0130 00")
	if err != nil {
		log.Fatal(err)
	}

	if result.Valid {
		fmt.Println(result.CountryName) // Germany
		fmt.Println(result.BankName)    // Commerzbank AG Cologne
		fmt.Println(result.BIC)         // COBADEFFXXX
	} else {
		fmt.Println(result.Error)     // human-readable reason
		fmt.Println(result.ErrorCode) // e.g. INVALID_COUNTRY
	}
}
```

Every method takes a `context.Context` as its first argument, so a caller's deadline and cancellation reach the request.

## Authentication

Every method except `CountryFormat` needs an API key, `LookupBIC` included. Without one the API answers HTTP 401 and the client returns `ErrAuthentication`. A free key covers 100 requests a month and arrives by email in seconds: request it at [ibanchecker.cash/api-docs](https://ibanchecker.cash/api-docs). Paid plans are at [ibanchecker.cash/pricing](https://ibanchecker.cash/pricing).

What a key can call follows its plan:

- A free key covers `Validate` only.
- `ValidateBulk`, `LookupBIC` and `PaymentQR` need the Basic plan or above (Basic, Starter, Growth, Enterprise).
- One bulk call takes 500 IBANs on Basic, 2,500 on Starter and 10,000 on Growth and Enterprise.
- `PaymentCheck` on a result is filled from the Basic plan, `Schemes` from the Starter plan.
- `Extract` needs the Growth plan or above (Growth, Enterprise).

A key whose email address has a verified account at [ibanchecker.cash/dashboard](https://ibanchecker.cash/dashboard) can try the methods its plan lacks: `ValidateBulk` with up to 10 IBANs per call, `LookupBIC`, `PaymentQR`, and `Extract` with up to 5,000 characters per call. The trial applies to any plan that lacks the method, so a Basic key with a verified account can try `Extract`. A call over the size the plan or the trial takes gets HTTP 400 with the code `TOO_MANY_IBANS` (bulk) or `TEXT_TOO_LONG` (extraction), returned as `ErrBadRequest`.

`CountryFormat` works without a key. It is limited to 100 requests an hour per IP, with or without one; beyond that the API answers HTTP 429 with the code `RATE_LIMIT_EXCEEDED`. The hourly limit applies to country formats only.

```go
client := ibanchecker.New("YOUR_API_KEY")
client := ibanchecker.New(os.Getenv("IBANCHECKER_API_KEY"))

formats := ibanchecker.New("") // CountryFormat only
```

The key is sent as `Authorization: Bearer <key>`. Requests made with it count against the monthly quota, which all keys of the same email address share: `Validate`, `LookupBIC` and `PaymentQR` count one request per call, `ValidateBulk` one per IBAN in the call, and `Extract` one per IBAN found (at least one per call). Once the quota is used up the API answers HTTP 429 with the code `QUOTA_EXCEEDED` until the 1st of the next month (UTC), and a call that costs more than the requests left this month gets the same answer.

### A method outside the key's plan

Outside the trial, a call the key's plan does not include gets HTTP 403 with the code `PLAN_REQUIRED`. The client has no sentinel of its own for 403, so the error unwraps to `ErrAPI`; tell it apart by `Status` or `Code`, and read `required_plan` (`"basic"` or `"growth"`) and `upgrade_url` from `Response`:

```go
var apiErr *ibanchecker.Error
if errors.As(err, &apiErr) && apiErr.Code == "PLAN_REQUIRED" {
	fmt.Println("Needs the", apiErr.Response["required_plan"], "plan:", apiErr.Response["upgrade_url"])
}
```

## Methods

| Method | API key | Description |
| --- | --- | --- |
| `Validate(ctx, iban)` | required, any plan | Validate a single IBAN. Returns a `*ValidationResult`. |
| `ValidateBulk(ctx, ibans)` | required, Basic or above | Validate a list: 500 IBANs on Basic, 2,500 on Starter, 10,000 on Growth and Enterprise (10 on the trial). Returns a `*BatchResult`. |
| `ValidateBulkIdempotent(ctx, ibans, key)` | required, Basic or above | The same with an idempotency key, so a retry is not charged twice. |
| `Extract(ctx, text)` | required, Growth or above | Find and validate IBANs in free text (up to 50,000 chars; 5,000 on the trial). Returns a `*BatchResult`. |
| `CountryFormat(ctx, country)` | optional | IBAN format spec for an ISO country code. Returns a `*FormatSpec`. |
| `LookupBIC(ctx, bic)` | required, Basic or above | Resolve an 8 or 11 character BIC. Returns a `*BankRecord`. |
| `PaymentQR(ctx, input)` | required, Basic or above | Draw the EPC payment QR code for a SEPA account. Returns the image as `[]byte`. |

### Bulk validation

```go
batch, err := client.ValidateBulk(ctx, []string{
	"DE89370400440532013000",
	"GB29NWBK60161331926819",
	"XX00",
})
if err != nil {
	log.Fatal(err)
}

fmt.Println(batch.ValidCount, "of", batch.Count, "valid")

for _, r := range batch.Results { // results come back in input order
	fmt.Println(r.IBAN, r.Valid)
}
```

A call that timed out may still have been charged. Send an idempotency key with it, and the same key with the same list is answered again within 24 hours without using more requests. The key is 16 to 128 visible ASCII characters. The default timeout is 10 seconds; give the client a longer one for a list of thousands.

```go
client := ibanchecker.New(apiKey, ibanchecker.WithTimeout(time.Minute))

b := make([]byte, 16)
if _, err := rand.Read(b); err != nil { // crypto/rand
	log.Fatal(err)
}
key := hex.EncodeToString(b) // keep it with the list until you have the answer

batch, err := client.ValidateBulkIdempotent(ctx, ibans, key)
```

### Payment check

`ValidationResult.PaymentCheck` holds what to read before you pay a valid IBAN: `BankStatus` (`"active"`, `"merged"`, `"closed"`, or empty when no bank is held for the code), `BankCodeWithdrawn`, and `Warnings`. A warning has a `Code` (`BANK_MERGED`, `BANK_CLOSED`, `BANK_CODE_WITHDRAWN`, `BANK_NOTICE`, `SORT_CODE_MISMATCH`, `NATIONAL_CHECK_FAILED`), a `Message`, and, where one is held, the bank's `Successor` and the `Source` of the notice.

None of it changes `Valid`, and it does not say whether the account exists or whose it is. It comes with the Basic plan and above; below it, on trial calls and on an invalid IBAN it is `nil`.

```go
result, err := client.Validate(ctx, "ES0200750418150200051332")
if check := result.PaymentCheck; check != nil {
	for _, w := range check.Warnings {
		fmt.Println(w.Code, w.Message)     // BANK_MERGED Banco Popular was absorbed by ...
		fmt.Println(w.Successor, w.Source) // Banco Santander https://www.santander.com/...
	}
}
```

### Payment schemes

`ValidationResult.Schemes` tells whether the bank takes part in SEPA Credit Transfer (`SCT`), SEPA Instant (`SCTInst`), the two direct debit schemes (`SDDCore`, `SDDB2B`) and Verification of Payee (`VOP`), as the EPC registers stand on the day of the call. Each is a `*bool`, `nil` when it is not known; all five are `nil` for a bank that has closed or merged.

It comes with the Starter plan and above; below it, on trial calls and when the bank is not in the directory it is `nil`. `LookupBIC` returns the same `Schemes` from the Basic plan.

```go
if s := result.Schemes; s != nil && s.SCTInst != nil && *s.SCTInst {
	fmt.Println("The bank takes instant payments")
}
```

### Payment QR code

`PaymentQR` draws the EPC payment QR code, also called GiroCode, that banking apps read to fill in a SEPA transfer. It returns the image itself, an SVG or a PNG.

```go
png, err := client.PaymentQR(ctx, ibanchecker.PaymentQRInput{
	IBAN:      "DE89370400440532013000",
	Name:      "Example GmbH", // the beneficiary
	Amount:    "49.90",        // euros
	Reference: "Invoice 2026-118",
	Format:    "png", // "svg" by default
	Size:      512,   // pixels, 128 to 2048
})
if err != nil {
	log.Fatal(err)
}
err = os.WriteFile("invoice.png", png, 0o644)
```

A code carries `Reference` (free text) or `StructuredReference` (ISO 11649, `RF...`), not both. `BIC`, `Purpose` and `Info` are optional. A field that cannot go into the code comes back as `ErrBadRequest` with the code `INVALID_QR_FIELD` and its name in `apiErr.Response["field"]`, and uses no request. Nothing is stored.

### Extract from text

```go
batch, err := client.Extract(ctx, "Please wire to DE89 3704 0044 0532 0130 00 by Friday.")
for _, r := range batch.Results {
	fmt.Println(r.IBAN, r.BankName)
}
```

### Country format and BIC lookup

`CountryFormat` works without a key; it is limited to 100 requests an hour per IP, with or without one. `LookupBIC` needs a key on the Basic plan or above, or a key with a verified account on the trial.

```go
spec, err := client.CountryFormat(ctx, "DE")
fmt.Println(spec.Length, spec.Example) // 22 DE89370400440532013000

for _, f := range spec.BbanFields {
	fmt.Printf("%s (%d)\n", f.Label, f.Length) // BLZ (8), Account No. (10)
}

bank, err := client.LookupBIC(ctx, "DEUTDEFF")
fmt.Println(bank.BankName, bank.City) // Deutsche Bank AG Frankfurt  FRANKFURT AM MAIN
```

### Tri-state fields are pointers

`NationalCheckValid`, `SEPA` and `SWIFT` are `*bool`, not `bool`. The API distinguishes false from absent and Go's zero value cannot, so a nil pointer means "not known for this IBAN" rather than "no".

```go
result, err := client.Validate(ctx, "DE84100100100532013000")
if result.Valid && result.NationalCheckValid != nil && !*result.NationalCheckValid {
	fmt.Println("Valid IBAN, but the account number looks mistyped.")
}
```

`NationalCheckValid` reports a domestic account check digit run on top of the ISO 13616 checksum, such as Germany's per-bank Prüfziffer or the UK sort-code and account modulus check. It is advisory: an IBAN with `Valid` true is a valid IBAN whatever this says.

### Bank logo

`ValidationResult.BankLogo` and `BankRecord.BankLogo` are a `*BankLogo` or `nil`. It carries the mark the ibanchecker.cash result card shows: a file for light backgrounds, a file for dark backgrounds (the same URL when one file reads on both), whether the dark file needs a light chip behind it, and the format (`svg`, `png` or `webp`). Logos come with the Basic plan and above: on the Free plan, trial calls included, the field is always `nil`. On a paid plan it is `nil` when no verified logo is held for the bank (every logo is checked by hand against the bank's current mark, so not every bank has one yet) or when the bank code belongs to an institution other than the BIC's holder. The logos are the banks' trademarks, provided to identify the bank.

```go
if logo := result.BankLogo; logo != nil {
	fmt.Println(logo.OnLight, logo.OnDark, logo.DarkNeedsLightBacking, logo.Format)
}
```

## Error handling

A malformed IBAN is **not** an error: `Validate` returns a `*ValidationResult` with `Valid` false. Errors come back when the API refuses the request (400, an empty IBAN included), the key (401) or the plan (403), when a country code or BIC is not found (404), when a limit is reached (429), and on server-side or transport problems.

Compare with `errors.Is` for the common branches, and reach for `errors.As` when you need the detail:

```go
bank, err := client.LookupBIC(ctx, "ZZZZZZZZ")
switch {
case errors.Is(err, ibanchecker.ErrNotFound):
	fmt.Println("No bank for that BIC")
case errors.Is(err, ibanchecker.ErrRateLimit):
	fmt.Println("The monthly quota is used up, or this call costs more than is left")
case errors.Is(err, ibanchecker.ErrAuthentication):
	fmt.Println("Missing or invalid API key")
}

var apiErr *ibanchecker.Error
if errors.As(err, &apiErr) {
	fmt.Println(apiErr.Status, apiErr.Code, apiErr.Message, apiErr.Response)
}
```

A `QUOTA_EXCEEDED` error also carries `upgrade_url` in `apiErr.Response`. A `PLAN_REQUIRED` error (HTTP 403) has no sentinel of its own and unwraps to `ErrAPI`; it carries `required_plan` and `upgrade_url` in `apiErr.Response`.

| Sentinel | Returned when |
| --- | --- |
| `ErrBadRequest` | HTTP 400, the request was malformed (`INVALID_QR_FIELD`, `INVALID_IDEMPOTENCY_KEY` among others), or over the size the plan or the trial takes (`TOO_MANY_IBANS`, `TEXT_TOO_LONG`) |
| `ErrAuthentication` | HTTP 401, the API key is missing (every method except `CountryFormat` needs one, `LookupBIC` included), invalid or inactive |
| `ErrNotFound` | HTTP 404, no such country code or BIC |
| `ErrRateLimit` | HTTP 429, the monthly quota, shared by all keys of the same email address, is used up or the call costs more than is left (`QUOTA_EXCEEDED`), or `CountryFormat`, with or without a key, went over 100 an hour per IP (`RATE_LIMIT_EXCEEDED`) |
| `ErrAPI` | any other error status, including HTTP 403 `PLAN_REQUIRED` (the key's plan does not include the method), or a body that could not be read |
| `ErrTransport` | the request never reached the API: DNS, TLS, connection, timeout |

## Timeouts and your own HTTP stack

```go
client := ibanchecker.New(apiKey, ibanchecker.WithTimeout(3*time.Second))

client := ibanchecker.New(apiKey, ibanchecker.WithHTTPClient(myClient))
```

`WithHTTPClient` replaces the whole client, so the timeout and the redirect policy below come from yours.

### Redirects are refused, not followed

The default client stops at a redirect and returns an `ErrTransport` naming the target. That is deliberate, for two reasons. `net/http` turns a POST into a GET on a 301, as the RFC asks, so an `http://` base URL would reach the https endpoint as a GET and come back `405 Method Not Allowed` with nothing to explain it. And a redirect to another host is how an API key travels somewhere it was never meant to go.

Use an `https` base URL and the situation does not arise.

## Raw responses

Every model keeps the untouched response body in `Raw`, so a field added to the API later is reachable without waiting for a client release.

```go
result, _ := client.Validate(ctx, "DE89370400440532013000")
fmt.Println(result.Raw["transfer_type"]) // SEPA+SWIFT
```

## Tests

```bash
go test ./...
```

The suite runs against `httptest` servers, so it needs no network.

## Links

- Website: https://ibanchecker.cash
- API documentation: https://ibanchecker.cash/api-docs
- OpenAPI spec: https://ibanchecker.cash/openapi.json
- Free online tools: https://ibanchecker.cash/tools

Clients for other languages: [Python](https://pypi.org/project/ibanchecker/), [PHP](https://packagist.org/packages/ibanchecker/client), [JavaScript](https://www.npmjs.com/package/@ibanchecker/client), [Ruby](https://rubygems.org/gems/ibanchecker), and an [MCP server](https://www.npmjs.com/package/@ibanchecker/mcp).

## License

MIT
