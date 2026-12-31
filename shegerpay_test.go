package shegerpay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The same values stand in the tests of every ShegerPay SDK.
const (
	testSecret = "whsec_test_secret_for_sdk_checks"
	testBody   = `{"event":"payment.verified","id":"9f2c4b7a1e3d5c80","timestamp":"2026-12-29T10:30:00Z","data":{"provider":"cbe","external_id":"FT26062K7WMY","amount":500,"status":"verified","mode":"live"}}`
	testOld    = "sha256=998ed8d9cf3266477260c365c89baa4dec453391e91f61387d201f3035881c39"
	testTime   = "1798540200"
	testV1     = "edce8f90c63e8541eff141bd109eeb5a8dd13a1b0e9645218f9f3f927e59a365"
	testReturn = "2289e0429d45940649024eca5e5bc71db7950a541418ba560f5ffbc64bf140fb"
)

const verifiedAnswer = `{"valid":true,"status":"verified","mode":"live","provider":"cbe","transaction_id":"FT26062K7WMY",
"amount":500,"sender":"A**** K*****","receiver":"Selam Coffee PLC","reference_id":"VRF-7K2M9Q-62K7WM",
"receipt_url":"https://example.com/r","saved":true,"sender_name_match":true}`

func hexHMAC(text string) string {
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(text))
	return hex.EncodeToString(mac.Sum(nil))
}

func signedAt(t time.Time, body string) string {
	return fmt.Sprintf("t=%d,v1=%s", t.Unix(), hexHMAC(fmt.Sprintf("%d.%s", t.Unix(), body)))
}

func TestWebhookSignature(t *testing.T) {
	if got := hexHMAC(testTime + "." + testBody); got != testV1 {
		t.Fatalf("shared v1 value: got %s", got)
	}
	now := time.Now()
	cases := []struct {
		name, body, header, secret string
		want                       bool
	}{
		{"old header", testBody, testOld, testSecret, true},
		{"old header, changed body", testBody + " ", testOld, testSecret, false},
		{"v2 shared value is too old", testBody, "t=" + testTime + ",v1=" + testV1, testSecret, false},
		{"v2 now", testBody, signedAt(now, testBody), testSecret, true},
		{"v2 now, changed body", testBody + " ", signedAt(now, testBody), testSecret, false},
		{"v2 4 minutes old", testBody, signedAt(now.Add(-4*time.Minute), testBody), testSecret, true},
		{"v2 6 minutes old", testBody, signedAt(now.Add(-6*time.Minute), testBody), testSecret, false},
		{"v2 6 minutes ahead", testBody, signedAt(now.Add(6*time.Minute), testBody), testSecret, false},
		{"other secret", testBody, signedAt(now, testBody), "whsec_other", false},
		{"no secret", testBody, testOld, "", false},
		{"empty", testBody, "", testSecret, false},
		{"word", testBody, "nonsense", testSecret, false},
		{"only t", testBody, "t=", testSecret, false},
		{"t without v1", testBody, "t=" + testTime, testSecret, false},
		{"t is not a number", testBody, "t=abc,v1=" + testV1, testSecret, false},
		{"huge t", testBody, "t=99999999999999999999999,v1=" + testV1, testSecret, false},
		{"empty v1", testBody, fmt.Sprintf("t=%d,v1=", now.Unix()), testSecret, false},
		{"short old", testBody, "sha256=998e", testSecret, false},
	}
	for _, c := range cases {
		if got := VerifyWebhookSignature(c.body, c.header, c.secret); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRedirectSignature(t *testing.T) {
	params := func(amount string) map[string]interface{} {
		return map[string]interface{}{
			"status": "paid", "short_code": "q7Hs2mPz9LkT4vXa", "transaction_id": "DHQ56AE0I7",
			"amount_paid": amount, "currency": "ETB",
		}
	}
	if !VerifyRedirectSignature(params("1500.0"), testReturn, testSecret) {
		t.Error("the shared value must be accepted")
	}
	if VerifyRedirectSignature(params("1.0"), testReturn, testSecret) {
		t.Error("a changed amount must be refused")
	}
	for _, signature := range []string{"", "nonsense"} {
		if VerifyRedirectSignature(params("1500.0"), signature, testSecret) {
			t.Errorf("%q must be refused", signature)
		}
	}
	mac := hmac.New(sha256.New, nil)
	mac.Write([]byte("paid|q7Hs2mPz9LkT4vXa|DHQ56AE0I7|1500.0|ETB"))
	if VerifyRedirectSignature(params("1500.0"), hex.EncodeToString(mac.Sum(nil)), "") {
		t.Error("an empty secret must be refused")
	}
}

type seen struct {
	method, uri, contentType string
	header                   http.Header
	body                     []byte
	json                     map[string]interface{}
	form                     map[string][]string
	fileName                 string
	file                     []byte
}

// pretend starts a server that keeps the last request and always gives one answer.
func pretend(t *testing.T, status int, answer string, headers ...string) (*Client, *seen) {
	t.Helper()
	last := &seen{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*last = seen{method: r.Method, uri: r.RequestURI, header: r.Header, contentType: r.Header.Get("Content-Type")}
		if strings.HasPrefix(last.contentType, "multipart/form-data") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				return
			}
			last.form = r.MultipartForm.Value
			file, head, err := r.FormFile("screenshot")
			if err != nil {
				t.Error(err)
				return
			}
			last.fileName = head.Filename
			last.file, _ = io.ReadAll(file)
		} else {
			last.body, _ = io.ReadAll(r.Body)
			_ = json.Unmarshal(last.body, &last.json)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient("sk_test_pretend", WithBaseURL(server.URL+"/"))
	if err != nil {
		t.Fatal(err)
	}
	return client, last
}

func (s *seen) check(t *testing.T, method, uri string, body map[string]interface{}) {
	t.Helper()
	if s.method != method || s.uri != uri {
		t.Errorf("got %s %s, want %s %s", s.method, s.uri, method, uri)
	}
	if got := s.header.Get("X-API-Key"); got != "sk_test_pretend" {
		t.Errorf("X-API-Key: %q", got)
	}
	if got := s.header.Get("User-Agent"); got != "ShegerPay-Go/2.4.0" {
		t.Errorf("User-Agent: %q", got)
	}
	if body == nil {
		if len(s.body) != 0 {
			t.Errorf("unexpected body %s", s.body)
		}
		return
	}
	if s.contentType != "application/json" {
		t.Errorf("Content-Type: %q", s.contentType)
	}
	if !reflect.DeepEqual(s.json, body) {
		t.Errorf("body: got %v, want %v", s.json, body)
	}
}

type obj = map[string]interface{}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestVerify(t *testing.T) {
	client, last := pretend(t, 200, verifiedAnswer)
	result, err := client.Verify(VerifyParams{Provider: "cbe", TransactionID: "FT26062K7WMY", Amount: 500})
	must(t, err)
	last.check(t, "POST", "/api/v1/verify", obj{"provider": "cbe", "transaction_id": "FT26062K7WMY", "amount": 500.0})
	if !result.Valid || !result.Verified || result.Status != "verified" || result.Provider != "cbe" ||
		result.TransactionID != "FT26062K7WMY" || result.Amount != 500 || result.Mode != "live" ||
		result.ReferenceID != "VRF-7K2M9Q-62K7WM" || result.Receiver != "Selam Coffee PLC" ||
		result.SenderNameMatch == nil || !*result.SenderNameMatch || result.Raw["saved"] != true {
		t.Errorf("result: %+v", result)
	}

	_, err = client.Verify(VerifyParams{Provider: "boa", TransactionID: "FT26062K7WMY", LookupOnly: true,
		SenderAccount: "1000", PhoneNumber: "0900000000", ExpectedSenderName: "Abebe Kebede", MerchantName: "Selam Coffee PLC"})
	must(t, err)
	last.check(t, "POST", "/api/v1/verify", obj{"provider": "boa", "transaction_id": "FT26062K7WMY", "lookup_only": true,
		"sender_account": "1000", "phone_number": "0900000000", "expected_sender_name": "Abebe Kebede", "merchant_name": "Selam Coffee PLC"})

	*last = seen{}
	for _, params := range []VerifyParams{{Provider: "cbe", Amount: 1}, {Provider: "cbe", TransactionID: "X"}, {TransactionID: "X", Amount: 1}} {
		if _, err := client.Verify(params); err == nil {
			t.Errorf("%+v must be refused before it is sent", params)
		}
	}
	if last.method != "" {
		t.Error("nothing may be sent when a field is missing")
	}
}

func TestRefusedReceiptIsNotAnError(t *testing.T) {
	client, _ := pretend(t, 200, `{"valid":false,"status":"failed","reason":"Not an Awash link","error_code":"AWASH_NUMERIC_TXNID_ONLY","wrong_account":true,"amount":null,"sender_name_match":null}`)
	result, err := client.Verify(VerifyParams{Provider: "awash", TransactionID: "123", Amount: 500})
	must(t, err)
	if result.Valid || result.Verified || result.ErrorCode != "AWASH_NUMERIC_TXNID_ONLY" || result.Reason != "Not an Awash link" ||
		!result.WrongAccount || result.SenderNameMatch != nil {
		t.Errorf("result: %+v", result)
	}
	if value, there := result.Raw["sender_name_match"]; !there || value != nil {
		t.Error("Raw must show that the bank gave no name")
	}
}

func TestQuickVerifyAndJob(t *testing.T) {
	client, last := pretend(t, 202, `{"valid":false,"status":"processing","verification_job_id":"job1"}`)
	result, err := client.QuickVerify("FT26062K7WMY", 500)
	must(t, err)
	last.check(t, "POST", "/api/v1/quick-verify", obj{"transaction_id": "FT26062K7WMY", "amount": 500.0})
	if result.VerificationJobID != "job1" || result.Valid {
		t.Errorf("result: %+v", result)
	}
	_, err = client.QuickVerifyWithOptions(QuickVerifyParams{TransactionID: "DHQ56AE0I7", Amount: 1500.5,
		ExpectedProvider: "telebirr", SenderAccount: "1000", ExpectedSenderName: "Abebe"})
	must(t, err)
	last.check(t, "POST", "/api/v1/quick-verify", obj{"transaction_id": "DHQ56AE0I7", "amount": 1500.5,
		"expected_provider": "telebirr", "sender_account": "1000", "expected_sender_name": "Abebe"})

	client, last = pretend(t, 200, `{"id":"job1","status":"verified","attempt":2,"max_attempts":5,"next_retry_at":null,"checked_providers":["cbe","boa"],"amount":500,"final_result":{"valid":true,"status":"verified"}}`)
	job, err := client.GetVerificationJob("job/1")
	must(t, err)
	last.check(t, "GET", "/api/v1/verify/jobs/job%2F1", nil)
	if job.ID != "job1" || job.Attempt != 2 || job.MaxAttempts != 5 || job.NextRetryAt != "" ||
		len(job.CheckedProviders) != 2 || job.FinalResult == nil || !job.FinalResult.Valid {
		t.Errorf("job: %+v", job)
	}
}

func TestVerifyImage(t *testing.T) {
	client, last := pretend(t, 200, verifiedAnswer)
	picture := []byte("\x89PNG\r\n\x1a\n\x00\xff")
	result, err := client.VerifyImage(picture)
	must(t, err)
	last.check(t, "POST", "/api/v1/verify-image", nil)
	if !result.Valid || string(last.file) != string(picture) || last.fileName != "receipt.png" || len(last.form) != 0 {
		t.Errorf("request: %+v", last)
	}
	_, err = client.VerifyImage(picture, map[string]string{"provider": "cbe", "amount": "500"})
	must(t, err)
	if !reflect.DeepEqual(last.form, map[string][]string{"provider": {"cbe"}, "amount": {"500"}}) {
		t.Errorf("form: %v", last.form)
	}

	path := filepath.Join(t.TempDir(), "photo.jpg")
	must(t, os.WriteFile(path, picture, 0o600))
	_, err = client.VerifyImageFile(path, VerifyImageParams{Provider: "cbe", Amount: 1500.5, SenderAccount: "1000",
		ExpectedSenderName: "አበበ", MerchantName: "Selam Coffee PLC", LookupOnly: true})
	must(t, err)
	want := map[string][]string{"provider": {"cbe"}, "amount": {"1500.5"}, "sender_account": {"1000"},
		"expected_sender_name": {"አበበ"}, "merchant_name": {"Selam Coffee PLC"}, "lookup_only": {"true"}}
	if !reflect.DeepEqual(last.form, want) || last.fileName != "photo.jpg" || string(last.file) != string(picture) {
		t.Errorf("request: %+v", last)
	}
	if _, err = client.VerifyImageFile(path+".no", VerifyImageParams{}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestProviders(t *testing.T) {
	client, last := pretend(t, 200, `{"total":1,"ethiopian":[{"id":"cbe"}]}`)
	answer, err := client.GetProviders()
	must(t, err)
	last.check(t, "GET", "/api/v1/providers", nil)
	if answer["total"] != 1.0 {
		t.Errorf("answer: %v", answer)
	}
}

func TestPaymentLinks(t *testing.T) {
	client, last := pretend(t, 200, `{"id":"L1","short_code":"q7Hs2mPz9LkT4vXa","payment_url":"https://pay.example.com/q7","status":"active","links":[{"id":"L1"}]}`)
	link, err := client.CreatePaymentLink("Order 42", 1500)
	must(t, err)
	last.check(t, "POST", "/api/v1/payment-links/", obj{"title": "Order 42", "amount": 1500.0, "currency": "ETB"})
	if link["payment_url"] != "https://pay.example.com/q7" {
		t.Errorf("link: %v", link)
	}
	_, err = client.CreatePaymentLink("Order 42", 1500, map[string]string{"link_type": "reusable", "selected_account_ids": `["a","b"]`})
	must(t, err)
	last.check(t, "POST", "/api/v1/payment-links/", obj{"title": "Order 42", "amount": 1500.0, "currency": "ETB",
		"link_type": "reusable", "selected_account_ids": []interface{}{"a", "b"}})
	_, err = client.CreatePaymentLinkWithOptions(PaymentLinkParams{Title: "Order 42", Amount: 1500, LinkType: "one_time",
		AmountMode: "fixed", SelectedAccountIDs: []string{"a"}, ExpiresInHours: 24, RedirectURL: "https://example.com/r",
		WebhookURL: "https://example.com/w", RequirePayerPhone: true, Extra: obj{"allow_quantity": true}})
	must(t, err)
	last.check(t, "POST", "/api/v1/payment-links/", obj{"title": "Order 42", "amount": 1500.0, "currency": "ETB",
		"link_type": "one_time", "amount_mode": "fixed", "selected_account_ids": []interface{}{"a"}, "expires_in_hours": 24.0,
		"redirect_url": "https://example.com/r", "webhook_url": "https://example.com/w", "require_payer_phone": true, "allow_quantity": true})

	links, err := client.ListPaymentLinks()
	must(t, err)
	last.check(t, "GET", "/api/v1/payment-links/", nil)
	if len(links) != 1 {
		t.Errorf("links: %v", links)
	}
	_, err = client.ListPaymentLinksWithArchived()
	must(t, err)
	last.check(t, "GET", "/api/v1/payment-links/?include_archived=true", nil)
	_, err = client.GetPaymentLink("q7Hs2mPz9LkT4vXa")
	must(t, err)
	last.check(t, "GET", "/api/v1/payment-links/q7Hs2mPz9LkT4vXa", nil)
	_, err = client.GetPaymentLinkStatus("q7Hs2mPz9LkT4vXa")
	must(t, err)
	last.check(t, "GET", "/api/v1/payment-links/q7Hs2mPz9LkT4vXa/status", nil)
	_, err = client.GetPaymentLinkStatus("q7Hs2mPz9LkT4vXa", "order1")
	must(t, err)
	last.check(t, "GET", "/api/v1/payment-links/q7Hs2mPz9LkT4vXa/orders/order1/status", nil)
	must(t, client.DeletePaymentLink("L1"))
	last.check(t, "DELETE", "/api/v1/payment-links/L1", nil)
}

func TestWebhooks(t *testing.T) {
	const hook = `{"id":"W1","url":"https://example.com/w","events":["*"],"status":"active","lastDelivery":"Never","lastStatus":null,"mode":"test","secret":"whsec_x"}`
	client, last := pretend(t, 200, hook)
	made, err := client.CreateWebhook("https://example.com/w", []string{"payment.verified"})
	must(t, err)
	last.check(t, "POST", "/api/v1/webhooks", obj{"url": "https://example.com/w", "events": []interface{}{"payment.verified"}})
	if made.ID != "W1" || made.Secret != "whsec_x" || made.Mode != "test" {
		t.Errorf("webhook: %+v", made)
	}
	_, err = client.CreateWebhook("https://example.com/w", nil)
	must(t, err)
	last.check(t, "POST", "/api/v1/webhooks", obj{"url": "https://example.com/w", "events": []interface{}{"*"}})
	_, err = client.TestWebhook("W1", "link.paid")
	must(t, err)
	last.check(t, "POST", "/api/v1/webhooks/test?event_type=link.paid&webhook_id=W1", nil)
	_, err = client.TestWebhook("W1", "")
	must(t, err)
	last.check(t, "POST", "/api/v1/webhooks/test?webhook_id=W1", nil)
	turned, err := client.RotateWebhookSecret("W1")
	must(t, err)
	last.check(t, "POST", "/api/v1/webhooks/W1/rotate-secret", nil)
	if turned.Secret != "whsec_x" {
		t.Errorf("webhook: %+v", turned)
	}
	must(t, client.DeleteWebhook("W1"))
	last.check(t, "DELETE", "/api/v1/webhooks/W1", nil)

	client, last = pretend(t, 200, "["+hook+"]")
	hooks, err := client.ListWebhooks()
	must(t, err)
	last.check(t, "GET", "/api/v1/webhooks", nil)
	if len(hooks) != 1 || hooks[0].ID != "W1" {
		t.Errorf("webhooks: %+v", hooks)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		status        int
		answer        string
		code, message string
	}{
		{400, `{"error":true,"error_code":"VAL_001","message":"Missing","suggestion":"Send it"}`, "VAL_001", "Missing"},
		{401, `{"error_code":"AUTH_REQUIRED","message":"No key"}`, "AUTH_REQUIRED", "No key"},
		{401, ``, "", "invalid API key"},
		{402, `{"detail":"No checks left"}`, "", "No checks left"},
		{403, `{"error":"insufficient_scope","required_scope":"webhooks:manage"}`, "insufficient_scope", "insufficient_scope"},
		{403, `{"detail":{"error":"insufficient_scope","message":"No right"}}`, "insufficient_scope", "No right"},
		{307, ``, "", "shegerpay request failed"},
		{422, `{"error_code":"VAL_INPUT","message":"Wrong form","fields":["body.url"]}`, "VAL_INPUT", "Wrong form"},
		{429, `{"error_code":"RATE_LIMITED","message":"Slow down"}`, "RATE_LIMITED", "Slow down"},
		{502, `<html>bad gateway</html>`, "", "shegerpay request failed"},
	}
	for _, c := range cases {
		client, _ := pretend(t, c.status, c.answer, "Retry-After", "7", "Location", "/elsewhere")
		_, errVerify := client.Verify(VerifyParams{Provider: "cbe", TransactionID: "X", Amount: 1})
		_, errImage := client.VerifyImage([]byte("x"))
		_, errList := client.ListPaymentLinks()
		for _, err := range []error{errVerify, errImage, errList, client.DeletePaymentLink("L1"), client.DeletePromoCode("P1")} {
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("%d: got %v, want an APIError", c.status, err)
			}
			if apiErr.StatusCode != c.status || apiErr.Code != c.code || apiErr.Message != c.message ||
				apiErr.RetryAfter != 7*time.Second || string(apiErr.Body) != c.answer {
				t.Errorf("%d: got %+v", c.status, apiErr)
			}
		}
	}
}

func TestClientSettings(t *testing.T) {
	if _, err := NewClient(""); err != ErrMissingAPIKey {
		t.Error(err)
	}
	if _, err := NewClient("nonsense"); err != ErrInvalidAPIKey {
		t.Error(err)
	}
	client, err := NewClient("sk_live_pretend")
	must(t, err)
	if client.http.Timeout != 60*time.Second || client.baseURL != "https://api.shegerpay.com" {
		t.Errorf("client: %+v", client)
	}

	wait := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-wait }))
	defer server.Close()
	defer close(wait)
	client, err = NewClient("sk_test_pretend", WithBaseURL(server.URL), WithTimeout(50*time.Millisecond))
	must(t, err)
	if _, err := client.GetProviders(); err == nil {
		t.Error("a slow answer must time out")
	}
}
