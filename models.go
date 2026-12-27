package ibanchecker

import "encoding/json"

// Tri-state fields are pointers on purpose. The API distinguishes false from
// absent, and Go's zero value cannot: a nil *bool means "not known for this
// IBAN", which is not the same answer as false.

// BankLogo is the bank's logo as the ibanchecker.cash result card shows it.
// The logos are the banks' trademarks, provided to identify the bank.
type BankLogo struct {
	// OnLight is the file to draw on a light background.
	OnLight string `json:"on_light"`
	// OnDark is the file to draw on a dark background; the same URL as OnLight
	// when one file reads on both.
	OnDark string `json:"on_dark"`
	// DarkNeedsLightBacking is true when OnDark has no dark variant: on a dark
	// surface, draw it on a light chip.
	DarkNeedsLightBacking bool `json:"dark_needs_light_backing"`
	// Format is "svg", "png" or "webp".
	Format string `json:"format"`
}

// PaymentWarning is one thing to read before paying the account.
type PaymentWarning struct {
	// Code is "BANK_MERGED", "BANK_CLOSED", "BANK_CODE_WITHDRAWN",
	// "BANK_NOTICE", "SORT_CODE_MISMATCH" or "NATIONAL_CHECK_FAILED".
	Code    string `json:"code"`
	Message string `json:"message"`
	// Successor is the bank that took over, empty when none is held.
	Successor string `json:"successor"`
	// Source is the address the notice comes from, empty when none is held.
	Source string `json:"source"`
}

// PaymentCheck is the bank's standing and the warnings a payer should read.
// None of it changes Valid, and it does not say whether the account exists or
// whose it is.
type PaymentCheck struct {
	// BankStatus is "active", "merged" or "closed", and empty when no bank is
	// held for the code.
	BankStatus string `json:"bank_status"`
	// BankCodeWithdrawn is true when the national register has withdrawn the
	// bank code while the institution goes on. Nil when no bank is held.
	BankCodeWithdrawn *bool            `json:"bank_code_withdrawn"`
	Warnings          []PaymentWarning `json:"warnings"`
}

// SchemeParticipation is the bank's place in the EPC registers on the day of
// the call. A flag is nil when it is not known, and all five are nil for a bank
// that has closed or merged.
type SchemeParticipation struct {
	// SCT is SEPA Credit Transfer.
	SCT *bool `json:"sct"`
	// SCTInst is SEPA Instant Credit Transfer.
	SCTInst *bool `json:"sct_inst"`
	// SDDCore is SEPA Direct Debit Core.
	SDDCore *bool `json:"sdd_core"`
	// SDDB2B is SEPA Direct Debit B2B.
	SDDB2B *bool `json:"sdd_b2b"`
	// VOP is Verification of Payee, as a responding bank that is ready for
	// operations.
	VOP *bool `json:"vop"`
}

// ValidationResult is the result of validating one IBAN.
//
// Valid is the primary flag. When it is false only IBAN, Formatted, Country,
// CountryName, Error and ErrorCode are populated.
type ValidationResult struct {
	Valid       bool   `json:"valid"`
	IBAN        string `json:"iban"`
	Formatted   string `json:"formatted"`
	CheckDigits string `json:"check_digits"`
	BBAN        string `json:"bban"`
	Country     string `json:"country"`
	CountryName string `json:"country_name"`

	BankName string `json:"bank_name"`
	BankType string `json:"bank_type"`
	BIC      string `json:"bic"`
	BankCity string `json:"bank_city"`

	// BankLogo is nil when no verified logo is held for the bank.
	BankLogo *BankLogo `json:"bank_logo"`

	BankCode      string `json:"bank_code"`
	BranchCode    string `json:"branch_code"`
	AccountNumber string `json:"account_number"`

	// NationalCheckValid reports a domestic account check digit run on top of
	// the ISO 13616 checksum, such as Germany's per-bank Pruefziffer or the UK
	// sort-code and account modulus check. It is advisory: an IBAN with Valid
	// true is a valid IBAN whatever this says. False usually means a
	// transcription error in the account number. Nil where the country has no
	// such scheme.
	NationalCheckValid *bool `json:"national_check_valid"`

	Currency     string `json:"currency"`
	CurrencyName string `json:"currency_name"`
	TransferType string `json:"transfer_type"`

	// SEPA reports whether the IBAN's country is in the SEPA zone. Nil when
	// the API did not say.
	SEPA *bool  `json:"sepa"`
	Flag string `json:"flag"`

	// PaymentCheck comes with the Basic plan and above. Nil below it, on trial
	// calls and on an invalid IBAN.
	PaymentCheck *PaymentCheck `json:"payment_check"`

	// Schemes comes with the Starter plan and above. Nil below it, on trial
	// calls, on an invalid IBAN and when the bank is not in the directory.
	Schemes *SchemeParticipation `json:"schemes"`

	// Error and ErrorCode explain why Valid is false.
	Error     string `json:"error"`
	ErrorCode string `json:"error_code"`

	// Raw is the untouched response body, so a field added to the API later is
	// reachable without waiting for a client release.
	Raw map[string]any `json:"-"`
}

func (r *ValidationResult) UnmarshalJSON(data []byte) error {
	type alias ValidationResult
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = ValidationResult(a)
	return json.Unmarshal(data, &r.Raw)
}

// BatchResult is the result of a bulk validation or a text extraction. Results
// come back in the same order as the input.
type BatchResult struct {
	Count        int                `json:"count"`
	ValidCount   int                `json:"valid_count"`
	InvalidCount int                `json:"invalid_count"`
	Results      []ValidationResult `json:"results"`

	// Raw is the untouched response body.
	Raw map[string]any `json:"-"`
}

func (b *BatchResult) UnmarshalJSON(data []byte) error {
	type alias BatchResult
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*b = BatchResult(a)
	return json.Unmarshal(data, &b.Raw)
}

// BbanField is one segment of a country's BBAN, in the order it appears in the
// IBAN.
type BbanField struct {
	Label       string `json:"label"`
	Length      int    `json:"length"`
	Type        string `json:"type"`
	Description string `json:"description"`

	// Raw is the untouched field object.
	Raw map[string]any `json:"-"`
}

func (f *BbanField) UnmarshalJSON(data []byte) error {
	type alias BbanField
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*f = BbanField(a)
	return json.Unmarshal(data, &f.Raw)
}

// FormatSpec is the IBAN format specification for one country.
type FormatSpec struct {
	CountryCode  string `json:"country_code"`
	CountryName  string `json:"country_name"`
	Length       int    `json:"length"`
	Currency     string `json:"currency"`
	CurrencyName string `json:"currency_name"`

	SEPA  *bool `json:"sepa"`
	SWIFT *bool `json:"swift"`

	FormatString string      `json:"format_string"`
	Example      string      `json:"example"`
	BbanFields   []BbanField `json:"bban_fields"`

	// Raw is the untouched response body.
	Raw map[string]any `json:"-"`
}

func (s *FormatSpec) UnmarshalJSON(data []byte) error {
	type alias FormatSpec
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*s = FormatSpec(a)
	return json.Unmarshal(data, &s.Raw)
}

// RegisteredOffice is the registered office as a public register gives it. For
// a foreign bank's branch it can be the bank's office abroad.
type RegisteredOffice struct {
	// Address is the whole address on one line.
	Address     string `json:"address"`
	PostalCode  string `json:"postal_code"`
	City        string `json:"city"`
	CountryCode string `json:"country_code"`
	// Source is "gleif", or "giava" for Banca d'Italia's register.
	Source string `json:"source"`
}

// ParentCompany is the group a bank belongs to.
type ParentCompany struct {
	Name        string `json:"name"`
	LegalName   string `json:"legal_name"`
	CountryCode string `json:"country_code"`
	CountryName string `json:"country_name"`
	LEI         string `json:"lei"`
}

// BankRecord is the institution behind a SWIFT/BIC code.
type BankRecord struct {
	BIC          string `json:"bic"`
	BIC8         string `json:"bic8"`
	BankCode     string `json:"bank_code"`
	CountryCode  string `json:"country_code"`
	LocationCode string `json:"location_code"`
	BranchCode   string `json:"branch_code"`
	BankName     string `json:"bank_name"`
	City         string `json:"city"`

	// BankLogo is nil when no verified logo is held for the bank.
	BankLogo *BankLogo `json:"bank_logo"`

	CountryName string `json:"country_name"`

	SEPA   *bool  `json:"sepa"`
	Type   string `json:"type"`
	Status string `json:"status"`

	Address    string               `json:"address"`
	PostalCode string               `json:"postal_code"`
	Schemes    *SchemeParticipation `json:"schemes"`

	// LEI is the Legal Entity Identifier GLEIF maps to the BIC.
	LEI string `json:"lei"`
	// LEILapsedSince is the date a lapsed LEI registration fell due, as
	// YYYY-MM-DD, and empty while it is current.
	LEILapsedSince   string            `json:"lei_lapsed_since"`
	RegisteredOffice *RegisteredOffice `json:"registered_office"`
	// ParentCompany is nil when no parent is held, which does not mean the bank
	// is independent.
	ParentCompany *ParentCompany `json:"parent_company"`

	// Raw is the untouched response body.
	Raw map[string]any `json:"-"`
}

func (b *BankRecord) UnmarshalJSON(data []byte) error {
	type alias BankRecord
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*b = BankRecord(a)
	return json.Unmarshal(data, &b.Raw)
}
