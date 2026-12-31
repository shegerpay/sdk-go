// Package shegerpay checks payment receipts of Ethiopian banks with ShegerPay.
//
//	client, err := shegerpay.NewClient("sk_test_YOUR_KEY")
//	result, err := client.Verify(shegerpay.VerifyParams{
//		Provider:      "cbe",
//		TransactionID: "FT26062K7WMY",
//		Amount:        500,
//	})
//	if err == nil && result.Valid {
//		// The money came.
//	}
package shegerpay

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	Version        = "2.4.0"
	DefaultBaseURL = "https://api.shegerpay.com"
)

// Errors
var (
	ErrInvalidAPIKey = errors.New("invalid API key format")
	ErrMissingAPIKey = errors.New("API key is required")
)

// APIError is returned for every HTTP answer that is not 2xx. A refused receipt
// is not an error: that is HTTP 200 with Valid false.
//
//	var apiErr *shegerpay.APIError
//	if errors.As(err, &apiErr) && apiErr.StatusCode == 429 { ... }
type APIError struct {
	StatusCode int           // the HTTP number
	Code       string        // error_code, for example "VAL_001". Empty when there is none.
	Message    string        // what went wrong, in words. The words can change.
	RetryAfter time.Duration // how long to wait, from the Retry-After header of a 429
	Body       []byte        // the raw answer
}

// Error gives the message, the HTTP number and the code.
func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s (HTTP %d, %s)", e.Message, e.StatusCode, e.Code)
	}
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.StatusCode)
}

// VerificationResult is the answer of a check. Look at Valid first.
type VerificationResult struct {
	Verified      bool    `json:"verified"` // the same as Valid
	Valid         bool    `json:"valid"`
	Status        string  `json:"status"`
	Provider      string  `json:"provider,omitempty"`
	TransactionID string  `json:"transaction_id,omitempty"`
	Amount        float64 `json:"amount,omitempty"`
	Reason        string  `json:"reason,omitempty"`
	Mode          string  `json:"mode,omitempty"`

	ReferenceID string `json:"reference_id,omitempty"` // save it with the order
	ErrorCode   string `json:"error_code,omitempty"`   // for example AWASH_NUMERIC_TXNID_ONLY
	// SenderNameMatch is set only when you sent ExpectedSenderName. It is nil
	// when you did not, and when the bank gave no name.
	SenderNameMatch *bool  `json:"sender_name_match,omitempty"`
	WrongAccount    bool   `json:"wrong_account,omitempty"` // paid to somebody else
	Sender          string `json:"sender,omitempty"`
	Receiver        string `json:"receiver,omitempty"`
	ReceiptURL      string `json:"receipt_url,omitempty"`
	// VerificationJobID is set when QuickVerify is still waiting for the bank.
	VerificationJobID string `json:"verification_job_id,omitempty"`
	// Raw is the whole answer.
	Raw map[string]interface{} `json:"-"`
}

// UnmarshalJSON reads the answer and keeps the whole of it in Raw.
func (r *VerificationResult) UnmarshalJSON(data []byte) error {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = resultFromMap(raw)
	return nil
}

func resultFromMap(raw map[string]interface{}) VerificationResult {
	valid, _ := raw["valid"].(bool)
	verified, _ := raw["verified"].(bool)
	wrongAccount, _ := raw["wrong_account"].(bool)
	r := VerificationResult{
		Verified:          verified || valid,
		Valid:             valid,
		Status:            textOf(raw["status"]),
		Provider:          textOf(raw["provider"]),
		TransactionID:     textOf(raw["transaction_id"]),
		Amount:            numberOf(raw["amount"]),
		Reason:            textOf(raw["reason"]),
		Mode:              textOf(raw["mode"]),
		ReferenceID:       textOf(raw["reference_id"]),
		ErrorCode:         textOf(raw["error_code"]),
		WrongAccount:      wrongAccount,
		Sender:            textOf(raw["sender"]),
		Receiver:          textOf(raw["receiver"]),
		ReceiptURL:        textOf(raw["receipt_url"]),
		VerificationJobID: textOf(raw["verification_job_id"]),
		Raw:               raw,
	}
	if match, ok := raw["sender_name_match"].(bool); ok {
		r.SenderNameMatch = &match
	}
	return r
}

func textOf(value interface{}) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func numberOf(value interface{}) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case string:
		number, _ := strconv.ParseFloat(v, 64)
		return number
	}
	return 0
}

// VerifyParams contains parameters for verification
type VerifyParams struct {
	Provider      string // cbe, telebirr, boa, awash, cbebirr, ebirr_kaafi or ebirr_coop
	TransactionID string // the receipt number or the receipt link
	Amount        float64
	// MerchantName is your name exactly as the bank writes it on the account.
	// Leave it out when your account is added in the dashboard.
	MerchantName  string
	SubProvider   string
	SenderAccount string // the payer's account number. BOA always needs it.

	PhoneNumber        string // the payer's phone. Needed for CBE Birr with only the number.
	ExpectedSenderName string // refuse the receipt when another person paid
	LookupOnly         bool   // only look: nothing is saved. Amount may then be left out.
}

// QuickVerifyParams is what QuickVerifyWithOptions sends.
type QuickVerifyParams struct {
	TransactionID      string
	Amount             float64
	ExpectedProvider   string // the bank, when you can guess it. Send telebirr for a Telebirr number.
	SenderAccount      string
	ExpectedSenderName string
}

// VerifyImageParams is what can go with a picture. Every field may be left out,
// but always send Amount: without it, a smaller payment also passes.
type VerifyImageParams struct {
	Provider           string // left out, the bank is found in the picture
	Amount             float64
	TransactionID      string
	SenderAccount      string
	PhoneNumber        string
	ExpectedSenderName string
	MerchantName       string
	LookupOnly         bool
}

// VerificationJob is a check that waits for the bank.
type VerificationJob struct {
	ID               string
	Status           string // processing until it is finished
	Attempt          int
	MaxAttempts      int
	NextRetryAt      string
	CheckedProviders []string
	TransactionID    string
	Amount           float64
	LastError        string
	FinalResult      *VerificationResult // nil until it is finished
	CreatedAt        string
	UpdatedAt        string
	Raw              map[string]interface{}
}

// Webhook is one address that gets our messages.
type Webhook struct {
	ID           string   `json:"id"`
	URL          string   `json:"url"`
	Events       []string `json:"events"`
	Status       string   `json:"status"`
	LastDelivery string   `json:"lastDelivery"`
	LastStatus   string   `json:"lastStatus"`
	Mode         string   `json:"mode"`
	// Secret is there only after CreateWebhook and RotateWebhookSecret.
	Secret string `json:"secret,omitempty"`
}

// PaymentLinkParams is what CreatePaymentLinkWithOptions sends.
type PaymentLinkParams struct {
	Title                string
	Amount               float64
	Currency             string // ETB when you leave it out
	Description          string
	LinkType             string // one_time (the usual) or reusable
	AmountMode           string // fixed, preset_options, customer_decides or minimum
	SelectedAccountIDs   []string
	ExpiresInHours       int // left out, the link never ends
	RedirectURL          string
	WebhookURL           string
	RequirePayerPhone    bool
	RequirePayerEmail    bool
	RequirePayerTelegram bool
	// Extra holds any other field, by its name in the API.
	Extra map[string]interface{}
}

// Client is the ShegerPay API client
type Client struct {
	apiKey  string
	baseURL string
	mode    string
	http    *http.Client
}

// NewClient creates a new ShegerPay client
func NewClient(apiKey string, opts ...ClientOption) (*Client, error) {
	if apiKey == "" {
		return nil, ErrMissingAPIKey
	}

	if !strings.HasPrefix(apiKey, "sk_test_") && !strings.HasPrefix(apiKey, "sk_live_") {
		return nil, ErrInvalidAPIKey
	}

	mode := "live"
	if strings.HasPrefix(apiKey, "sk_test_") {
		mode = "test"
	}

	client := &Client{
		apiKey:  apiKey,
		baseURL: DefaultBaseURL,
		mode:    mode,
		http: &http.Client{
			Timeout: 60 * time.Second,
			// The key must never follow a redirect to another address.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}

	for _, opt := range opts {
		opt(client)
	}

	return client, nil
}

// ClientOption is a function that configures the client
type ClientOption func(*Client)

// WithBaseURL sets a custom base URL
func WithBaseURL(url string) ClientOption {
	return func(c *Client) {
		c.baseURL = strings.TrimSuffix(url, "/")
	}
}

// WithTimeout sets how long a request may take (60 seconds unless set)
func WithTimeout(d time.Duration) ClientOption {
	return func(c *Client) {
		c.http.Timeout = d
	}
}

// Verify checks a receipt by its number or link.
func (c *Client) Verify(params VerifyParams) (*VerificationResult, error) {
	if params.TransactionID == "" {
		return nil, errors.New("TransactionID is required")
	}
	if params.Amount <= 0 && !params.LookupOnly {
		return nil, errors.New("Amount is required")
	}

	provider := params.Provider
	if provider == "" {
		if strings.Contains(strings.ToLower(params.TransactionID), "cs.bankofabyssinia.com/slip/?trx=") {
			provider = "boa"
		}
	}
	if provider == "" {
		return nil, errors.New("Provider is required for ambiguous transaction references. Pass Provider explicitly or use QuickVerify")
	}

	payload := map[string]interface{}{
		"provider":       provider,
		"transaction_id": params.TransactionID,
	}
	if params.Amount > 0 {
		payload["amount"] = params.Amount
	}
	addText(payload, "merchant_name", params.MerchantName)
	addText(payload, "sub_provider", params.SubProvider)
	addText(payload, "sender_account", params.SenderAccount)
	addText(payload, "phone_number", params.PhoneNumber)
	addText(payload, "expected_sender_name", params.ExpectedSenderName)
	if params.LookupOnly {
		payload["lookup_only"] = true
	}

	result := &VerificationResult{}
	err := c.requestJSON("POST", "/api/v1/verify", payload, result)
	return result, err
}

// QuickVerify checks a receipt when you do not know the bank. transactionID may
// be a typed number or the raw text of a scanned QR code.
func (c *Client) QuickVerify(transactionID string, amount float64) (*VerificationResult, error) {
	return c.QuickVerifyWithOptions(QuickVerifyParams{TransactionID: transactionID, Amount: amount})
}

// QuickVerifyWithOptions is QuickVerify with the bank you guess, the payer's
// account or the payer's name. When the bank is slow the answer has a
// VerificationJobID: ask for it later with GetVerificationJob.
func (c *Client) QuickVerifyWithOptions(params QuickVerifyParams) (*VerificationResult, error) {
	payload := map[string]interface{}{
		"transaction_id": params.TransactionID,
		"amount":         params.Amount,
	}
	addText(payload, "expected_provider", params.ExpectedProvider)
	addText(payload, "sender_account", params.SenderAccount)
	addText(payload, "expected_sender_name", params.ExpectedSenderName)

	result := &VerificationResult{}
	err := c.requestJSON("POST", "/api/v1/quick-verify", payload, result)
	return result, err
}

// GetVerificationJob tells how a waiting check ended.
func (c *Client) GetVerificationJob(jobID string) (*VerificationJob, error) {
	if jobID == "" {
		return nil, errors.New("jobID is required")
	}
	var raw map[string]interface{}
	if err := c.request("GET", "/api/v1/verify/jobs/"+url.PathEscape(jobID), nil, &raw); err != nil {
		return nil, err
	}
	job := &VerificationJob{
		ID:            textOf(raw["id"]),
		Status:        textOf(raw["status"]),
		Attempt:       int(numberOf(raw["attempt"])),
		MaxAttempts:   int(numberOf(raw["max_attempts"])),
		NextRetryAt:   textOf(raw["next_retry_at"]),
		TransactionID: textOf(raw["transaction_id"]),
		Amount:        numberOf(raw["amount"]),
		LastError:     textOf(raw["last_error"]),
		CreatedAt:     textOf(raw["created_at"]),
		UpdatedAt:     textOf(raw["updated_at"]),
		Raw:           raw,
	}
	if providers, ok := raw["checked_providers"].([]interface{}); ok {
		for _, provider := range providers {
			job.CheckedProviders = append(job.CheckedProviders, textOf(provider))
		}
	}
	if final, ok := raw["final_result"].(map[string]interface{}); ok {
		result := resultFromMap(final)
		job.FinalResult = &result
	}
	return job, nil
}

// GetProviders lists the banks.
func (c *Client) GetProviders() (map[string]interface{}, error) {
	var result map[string]interface{}
	err := c.request("GET", "/api/v1/providers", nil, &result)
	return result, err
}

func addText(payload map[string]interface{}, name, value string) {
	if value != "" {
		payload[name] = value
	}
}

// GetHistory gets transaction history
func (c *Client) GetHistory() ([]map[string]interface{}, error) {
	var result []map[string]interface{}
	err := c.request("GET", "/api/v1/history", nil, &result)
	return result, err
}

func (c *Client) request(method, path string, data url.Values, result interface{}) error {
	if data == nil {
		return c.send(method, path, nil, "", result)
	}
	return c.send(method, path, strings.NewReader(data.Encode()), "application/x-www-form-urlencoded", result)
}

func (c *Client) requestJSON(method, path string, payload map[string]interface{}, result interface{}) error {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.send(method, path, bytes.NewReader(bodyBytes), "application/json", result)
}

// send does every request, so the headers and the errors are the same everywhere.
func (c *Client) send(method, path string, body io.Reader, contentType string, result interface{}) error {
	req, err := http.NewRequest(method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("User-Agent", "ShegerPay-Go/"+Version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return newAPIError(resp, respBody)
	}
	if result == nil || len(bytes.TrimSpace(respBody)) == 0 {
		return nil
	}
	return json.Unmarshal(respBody, result)
}

func newAPIError(resp *http.Response, body []byte) *APIError {
	apiErr := &APIError{StatusCode: resp.StatusCode, Body: body}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		apiErr.RetryAfter = time.Duration(seconds) * time.Second
	}
	var answer map[string]interface{}
	_ = json.Unmarshal(body, &answer) // a page that is not JSON has no code
	if detail, ok := answer["detail"].(map[string]interface{}); ok {
		answer = detail
	}
	// "error" is true in some answers and a word such as insufficient_scope in others.
	word, _ := answer["error"].(string)
	apiErr.Code, _ = answer["error_code"].(string)
	if apiErr.Code == "" {
		apiErr.Code = word
	}
	for _, value := range []interface{}{answer["message"], answer["detail"], word} {
		if text, ok := value.(string); ok && text != "" {
			apiErr.Message = text
			return apiErr
		}
	}
	apiErr.Message = "shegerpay request failed"
	if resp.StatusCode == http.StatusUnauthorized {
		apiErr.Message = "invalid API key"
	}
	return apiErr
}

// VerifyImage verifies a payment from a receipt image/screenshot (or PDF).
//
// Works for ANY supported bank — the backend reads the receipt's QR code (CBE,
// Telebirr, BOA…) or OCRs the reference and auto-detects the provider. Just pass
// the raw image bytes; no need to know the bank or pre-extract the reference.
// Optional fields (amount, provider, transaction_id, merchant_name,
// sender_account, expected_sender_name) may be passed via opts.
func (c *Client) VerifyImage(screenshot []byte, opts ...map[string]string) (*VerificationResult, error) {
	fields := map[string]string{}
	if len(opts) > 0 {
		for k, v := range opts[0] {
			fields[k] = v
		}
	}
	var result VerificationResult
	if err := c.requestMultipart("/api/v1/verify-image", fields, "screenshot", "receipt.png", screenshot, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// VerifyImageWithOptions is VerifyImage with named options.
func (c *Client) VerifyImageWithOptions(screenshot []byte, params VerifyImageParams) (*VerificationResult, error) {
	return c.verifyImage(screenshot, "receipt.png", params)
}

// VerifyImageFile reads the picture from a file and checks it.
func (c *Client) VerifyImageFile(path string, params VerifyImageParams) (*VerificationResult, error) {
	screenshot, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return c.verifyImage(screenshot, filepath.Base(path), params)
}

func (c *Client) verifyImage(screenshot []byte, fileName string, params VerifyImageParams) (*VerificationResult, error) {
	fields := map[string]string{}
	for name, value := range map[string]string{
		"provider":             params.Provider,
		"transaction_id":       params.TransactionID,
		"sender_account":       params.SenderAccount,
		"phone_number":         params.PhoneNumber,
		"expected_sender_name": params.ExpectedSenderName,
		"merchant_name":        params.MerchantName,
	} {
		if value != "" {
			fields[name] = value
		}
	}
	if params.Amount > 0 {
		fields["amount"] = strconv.FormatFloat(params.Amount, 'f', -1, 64)
	}
	if params.LookupOnly {
		fields["lookup_only"] = "true"
	}
	var result VerificationResult
	if err := c.requestMultipart("/api/v1/verify-image", fields, "screenshot", fileName, screenshot, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// requestMultipart POSTs multipart/form-data with a single file part plus any
// extra form fields. Used by VerifyImage (the endpoint requires the file part
// to be named exactly "screenshot").
func (c *Client) requestMultipart(path string, fields map[string]string, fileField, fileName string, fileData []byte, result interface{}) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return err
		}
	}
	fw, err := w.CreateFormFile(fileField, fileName)
	if err != nil {
		return err
	}
	if _, err := fw.Write(fileData); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.send("POST", path, &buf, w.FormDataContentType(), result)
}

// CreatePaymentLink makes a link to pay. The address for the customer is in
// payment_url. opts are other fields by their name in the API; for a list write
// it as JSON, for example `["id1","id2"]`.
func (c *Client) CreatePaymentLink(title string, amount float64, opts ...map[string]string) (map[string]interface{}, error) {
	payload := map[string]interface{}{"title": title, "amount": amount, "currency": "ETB"}
	if len(opts) > 0 {
		for k, v := range opts[0] {
			payload[k] = v
			switch k {
			case "selected_account_ids", "amount_options", "promo_code_ids", "custom_fields", "support_links":
				if json.Valid([]byte(v)) {
					payload[k] = json.RawMessage(v)
				}
			}
		}
	}
	return c.createPaymentLink(payload)
}

// CreatePaymentLinkWithOptions is CreatePaymentLink with named options.
func (c *Client) CreatePaymentLinkWithOptions(params PaymentLinkParams) (map[string]interface{}, error) {
	payload := map[string]interface{}{"title": params.Title, "amount": params.Amount, "currency": "ETB"}
	addText(payload, "currency", params.Currency)
	addText(payload, "description", params.Description)
	addText(payload, "link_type", params.LinkType)
	addText(payload, "amount_mode", params.AmountMode)
	addText(payload, "redirect_url", params.RedirectURL)
	addText(payload, "webhook_url", params.WebhookURL)
	if len(params.SelectedAccountIDs) > 0 {
		payload["selected_account_ids"] = params.SelectedAccountIDs
	}
	if params.ExpiresInHours > 0 {
		payload["expires_in_hours"] = params.ExpiresInHours
	}
	if params.RequirePayerPhone {
		payload["require_payer_phone"] = true
	}
	if params.RequirePayerEmail {
		payload["require_payer_email"] = true
	}
	if params.RequirePayerTelegram {
		payload["require_payer_telegram"] = true
	}
	for k, v := range params.Extra {
		payload[k] = v
	}
	return c.createPaymentLink(payload)
}

func (c *Client) createPaymentLink(payload map[string]interface{}) (map[string]interface{}, error) {
	var result map[string]interface{}
	// Keep the slash at the end: without it nothing is made.
	if err := c.requestJSON("POST", "/api/v1/payment-links/", payload, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// ListPaymentLinks returns your newest 50 links, without the archived ones.
func (c *Client) ListPaymentLinks() ([]map[string]interface{}, error) {
	return c.listPaymentLinks("/api/v1/payment-links/")
}

// ListPaymentLinksWithArchived returns your newest 50 links, also the archived ones.
func (c *Client) ListPaymentLinksWithArchived() ([]map[string]interface{}, error) {
	return c.listPaymentLinks("/api/v1/payment-links/?include_archived=true")
}

func (c *Client) listPaymentLinks(path string) ([]map[string]interface{}, error) {
	var result struct {
		Links []map[string]interface{} `json:"links"`
	}
	if err := c.request("GET", path, nil, &result); err != nil {
		return nil, err
	}
	return result.Links, nil
}

// GetPaymentLink reads one link by its short code.
func (c *Client) GetPaymentLink(shortCode string) (map[string]interface{}, error) {
	if shortCode == "" {
		return nil, errors.New("shortCode is required")
	}
	var result map[string]interface{}
	err := c.request("GET", "/api/v1/payment-links/"+url.PathEscape(shortCode), nil, &result)
	return result, err
}

// GetPaymentLinkStatus tells if a link is paid: status is active, submitted,
// verifying, paid or completed. For a reusable link also give the order id, to
// get the status of that one order.
func (c *Client) GetPaymentLinkStatus(shortCode string, orderID ...string) (map[string]interface{}, error) {
	if shortCode == "" {
		return nil, errors.New("shortCode is required")
	}
	if len(orderID) > 0 && orderID[0] != "" {
		return c.GetPaymentLinkOrderStatus(shortCode, orderID[0])
	}
	var result map[string]interface{}
	err := c.request("GET", "/api/v1/payment-links/"+url.PathEscape(shortCode)+"/status", nil, &result)
	return result, err
}

// DeletePaymentLink deletes a link by its id (not its short code).
func (c *Client) DeletePaymentLink(linkID string) error {
	if linkID == "" {
		return errors.New("linkID is required")
	}
	return c.request("DELETE", "/api/v1/payment-links/"+url.PathEscape(linkID), nil, nil)
}

// CreateWebhook adds an https address that gets our messages. Give the events
// you want, or nil for all. Keep the Secret of the answer: it is shown only this
// one time. The key needs the webhook right.
func (c *Client) CreateWebhook(address string, events []string) (*Webhook, error) {
	if len(events) == 0 {
		events = []string{"*"}
	}
	hook := &Webhook{}
	if err := c.requestJSON("POST", "/api/v1/webhooks", map[string]interface{}{"url": address, "events": events}, hook); err != nil {
		return nil, err
	}
	return hook, nil
}

// ListWebhooks lists your webhooks, without their secrets.
func (c *Client) ListWebhooks() ([]Webhook, error) {
	var hooks []Webhook
	err := c.request("GET", "/api/v1/webhooks", nil, &hooks)
	return hooks, err
}

// DeleteWebhook removes a webhook.
func (c *Client) DeleteWebhook(webhookID string) error {
	if webhookID == "" {
		return errors.New("webhookID is required")
	}
	return c.request("DELETE", "/api/v1/webhooks/"+url.PathEscape(webhookID), nil, nil)
}

// TestWebhook sends a test message to your webhook. An empty eventType is
// payment.verified.
func (c *Client) TestWebhook(webhookID, eventType string) (map[string]interface{}, error) {
	query := url.Values{"webhook_id": {webhookID}}
	if eventType != "" {
		query.Set("event_type", eventType)
	}
	var result map[string]interface{}
	err := c.request("POST", "/api/v1/webhooks/test?"+query.Encode(), nil, &result)
	return result, err
}

// RotateWebhookSecret gives a new secret. The old one stops at once.
func (c *Client) RotateWebhookSecret(webhookID string) (*Webhook, error) {
	if webhookID == "" {
		return nil, errors.New("webhookID is required")
	}
	hook := &Webhook{}
	if err := c.request("POST", "/api/v1/webhooks/"+url.PathEscape(webhookID)+"/rotate-secret", nil, hook); err != nil {
		return nil, err
	}
	return hook, nil
}

// CreatePromoCode creates a reusable ShegerPay promo code. Requires a secret key and discount_codes entitlement.
func (c *Client) CreatePromoCode(params map[string]interface{}) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := c.requestJSON("POST", "/api/v1/promo-codes/", promoPayload(params), &result)
	return result, err
}

// ListPromoCodes lists reusable promo codes for the merchant.
func (c *Client) ListPromoCodes() ([]map[string]interface{}, error) {
	var result []map[string]interface{}
	err := c.request("GET", "/api/v1/promo-codes/", nil, &result)
	return result, err
}

// UpdatePromoCode updates a reusable promo code.
func (c *Client) UpdatePromoCode(codeID string, params map[string]interface{}) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := c.requestJSON("PATCH", "/api/v1/promo-codes/"+codeID, promoPayload(params), &result)
	return result, err
}

// DeletePromoCode deletes a reusable promo code.
func (c *Client) DeletePromoCode(codeID string) error {
	return c.request("DELETE", "/api/v1/promo-codes/"+codeID, nil, nil)
}

// ValidatePromoCode previews a promo code before payment. It does not consume usage.
func (c *Client) ValidatePromoCode(code string, amount float64, opts map[string]interface{}) (map[string]interface{}, error) {
	payload := map[string]interface{}{"code": code, "amount": amount}
	for k, v := range opts {
		payload[k] = v
	}
	var result map[string]interface{}
	err := c.requestJSON("POST", "/api/v1/promo-codes/validate", payload, &result)
	return result, err
}

// RedeemPromoCode consumes a promo code once after a verified transaction.
func (c *Client) RedeemPromoCode(code string, amount float64, transactionID string, opts map[string]interface{}) (map[string]interface{}, error) {
	payload := map[string]interface{}{"code": code, "amount": amount, "transaction_id": transactionID}
	for k, v := range opts {
		payload[k] = v
	}
	var result map[string]interface{}
	err := c.requestJSON("POST", "/api/v1/promo-codes/redeem", payload, &result)
	return result, err
}

// ApplyPaymentLinkCoupon previews a promo code against a ShegerPay payment link.
func (c *Client) ApplyPaymentLinkCoupon(shortCode, code string, amount float64, quantity int, opts ...map[string]interface{}) (map[string]interface{}, error) {
	payload := map[string]interface{}{"code": code, "quantity": quantity}
	if amount > 0 {
		payload["amount"] = amount
	}
	if len(opts) > 0 {
		for k, v := range opts[0] {
			payload[k] = v
		}
	}
	var result map[string]interface{}
	err := c.requestJSON("POST", "/api/v1/payment-links/"+shortCode+"/apply-coupon", payload, &result)
	return result, err
}

// GetPaymentLinkOrderStatus returns the source-of-truth status for one checkout order.
func (c *Client) GetPaymentLinkOrderStatus(shortCode, orderID string) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := c.request("GET", "/api/v1/payment-links/"+url.PathEscape(shortCode)+"/orders/"+url.PathEscape(orderID)+"/status", nil, &result)
	return result, err
}

func promoPayload(params map[string]interface{}) map[string]interface{} {
	payload := map[string]interface{}{}
	for k, v := range params {
		switch k {
		case "discountType":
			payload["discount_type"] = v
		case "discountValue":
			payload["discount_value"] = v
		case "discountPercent":
			payload["discount_percent"] = v
		case "maxDiscountAmount":
			payload["max_discount_amount"] = v
		case "minOrderAmount":
			payload["min_order_amount"] = v
		case "maxUses":
			payload["max_uses"] = v
		case "maxUsesPerCustomer":
			payload["max_uses_per_customer"] = v
		case "startsAt":
			payload["starts_at"] = v
		case "expiresAt":
			payload["expires_at"] = v
		case "appliesToLinkIds":
			payload["applies_to_link_ids"] = v
		case "allowedProviders":
			payload["allowed_providers"] = v
		default:
			payload[k] = v
		}
	}
	return payload
}

// VerifyWebhookSignature verifies a webhook signature.
//
// Pass the X-ShegerPay-Signature-V2 header: it also covers the time, so an old
// message sent again is refused after 5 minutes. The older X-ShegerPay-Signature
// still works, without that protection.
func VerifyWebhookSignature(payload, signature, secret string) bool {
	if secret == "" {
		return false
	}
	if rest, ok := strings.CutPrefix(signature, "t="); ok {
		sent, v1, _ := strings.Cut(rest, ",v1=")
		seconds, err := strconv.ParseInt(sent, 10, 64)
		age := time.Now().Unix() - seconds
		if err != nil || age > 300 || age < -300 {
			return false
		}
		payload, signature = sent+"."+payload, "sha256="+v1
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}

// VerifyRedirectSignature checks the return address of a payment link. secret is
// the webhook_secret of the link. Give amount_paid as the text in the address.
func VerifyRedirectSignature(params map[string]interface{}, signature, secret string) bool {
	if signature == "" || secret == "" {
		return false
	}
	// status|short_code|transaction_id|amount_paid|currency, each exactly as it
	// stands in the address the customer came back on.
	payload := strings.Join([]string{
		firstRedirectParam(params, "status", "status"),
		firstRedirectParam(params, "short_code", "shortCode"),
		firstRedirectParam(params, "transaction_id", "transactionId"),
		firstRedirectParam(params, "amount_paid", "amountPaid"),
		firstRedirectParam(params, "currency", "currency"),
	}, "|")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(strings.TrimPrefix(signature, "sha256=")))
}

func firstRedirectParam(params map[string]interface{}, snake, camel string) string {
	for _, key := range []string{snake, camel} {
		if value, ok := params[key]; ok && value != nil {
			return fmt.Sprint(value)
		}
	}
	return ""
}
