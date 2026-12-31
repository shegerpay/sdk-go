# ShegerPay for Go

<p align="center"><img src="logo.png" alt="ShegerPay" width="160" /></p>

Check if a bank payment in Ethiopia really came: send the receipt number or a picture, and get a clear yes or no.

Version 2.4.0. Full documentation: https://shegerpay.com/docs

## Install

```bash
go get github.com/shegerpay/sdk-go/v2@v2.4.0
```

The `/v2` belongs to the address. You need Go 1.21 or newer, and nothing else.

## Check a receipt

Make a key on the API keys page of your dashboard. Keep it on your server: never put it in a web page, a mobile app or a public place.

```go
package main

import (
	"fmt"
	"log"
	"os"

	shegerpay "github.com/shegerpay/sdk-go/v2"
)

func main() {
	client, err := shegerpay.NewClient(os.Getenv("SHEGERPAY_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	result, err := client.Verify(shegerpay.VerifyParams{
		Provider:      "cbe",
		TransactionID: "FT26062K7WMY",
		Amount:        500,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Valid) // true: the money came
}
```

Always send the amount. Without it, a smaller payment also passes.

Before you go live, add your bank accounts in the dashboard. Only then do we look if the money came to you, and not to somebody else.

## Read the answer

Look at `Valid` first. A refused receipt is not an error, it is a normal answer with `Valid` false.

| Status | What to do |
|---|---|
| `verified` | The money came. Deliver. |
| `failed` | Do not deliver. `Reason` says why in words. `WrongAccount` is true when it was paid to somebody else. |
| `already_verified` | This receipt was used before. Do not deliver a second time. |
| `service_unavailable` | The bank did not answer. The receipt can still be good: keep the order waiting and ask again. |
| `processing`, `pending`, `pending_email_verification` | Still waiting. Ask again later. |

```go
switch {
case result.Valid:
	fmt.Println("Deliver. Reference:", result.ReferenceID)
case result.Status == "service_unavailable":
	fmt.Println("The bank is silent. Ask again later.")
default:
	fmt.Println("Refused:", result.Reason, result.ErrorCode)
}
```

Save `ReferenceID` with the order: with it we can find the check. `Raw` has the whole answer.

## With a picture

A screenshot or a photo of the receipt, up to 12 MB. We find the bank and the number ourselves.

```go
result, err := client.VerifyImageFile("receipt.jpg", shegerpay.VerifyImageParams{Amount: 500})
if err != nil {
	return err
}
fmt.Println(result.Valid, result.Provider, result.TransactionID)
```

When you already have the bytes, use `VerifyImageWithOptions(bytes, params)`.

## When you do not know the bank

```go
result, err := client.QuickVerifyWithOptions(shegerpay.QuickVerifyParams{
	TransactionID: "FT26062K7WMY",
	Amount:        500,
})
if err != nil {
	return err
}
if result.VerificationJobID != "" {
	// The bank is slow. Ask for this job later, or wait for the webhook.
	job, err := client.GetVerificationJob(result.VerificationJobID)
	if err != nil {
		return err
	}
	if job.FinalResult != nil {
		fmt.Println(job.FinalResult.Valid)
	}
}
```

Without options, `client.QuickVerify("FT26062K7WMY", 500)` does the same.

For a Telebirr number send `telebirr` as the expected bank: we do not try Telebirr by ourselves. With a test key this request asks no bank either: it follows the same test rules as a normal check.

## Who paid?

Send the name of the payer to refuse a receipt that another person paid. "Abebe" fits "Abebe Kebede", and small typing mistakes are fine. A refused receipt is not used up.

```go
result, err := client.Verify(shegerpay.VerifyParams{
	Provider:           "telebirr",
	TransactionID:      "DHQ56AE0I7",
	Amount:             500,
	ExpectedSenderName: "Abebe Kebede",
})
if err != nil {
	return err
}
if result.SenderNameMatch == nil {
	fmt.Println("The bank gave no name")
} else {
	fmt.Println(*result.SenderNameMatch)
}
```

`SenderNameMatch` is nil when the bank gives no name. The check can then still pass.

## Payment links

A page where the customer sees your accounts, pays with their own bank app and sends the receipt. The money goes straight to you.

```go
link, err := client.CreatePaymentLinkWithOptions(shegerpay.PaymentLinkParams{
	Title:       "Order 42",
	Amount:      1500,
	RedirectURL: "https://example.com/thanks",
})
if err != nil {
	return err
}
fmt.Println(link["payment_url"]) // send this to the customer

status, err := client.GetPaymentLinkStatus(link["short_code"].(string))
if err != nil {
	return err
}
fmt.Println(status["status"]) // active, submitted, verifying, paid or completed
```

There are also `ListPaymentLinks`, `GetPaymentLink` and `DeletePaymentLink`. To delete, give the `id` of the link, not its short code.

## Webhooks

We send a message to your server when something happens. The key needs the webhook right: choose **More options** when you make the key.

```go
hook, err := client.CreateWebhook("https://example.com/shegerpay", []string{"payment.verified", "link.paid"})
if err != nil {
	return err
}
fmt.Println(hook.Secret) // save it now: it is shown only this one time

if _, err := client.TestWebhook(hook.ID, "payment.verified"); err != nil {
	return err
}
```

There are also `ListWebhooks`, `DeleteWebhook` and `RotateWebhookSecret`.

Check every message before you trust it. Use the body exactly as it came, before you turn it into JSON, and the header `X-ShegerPay-Signature-V2`. It also covers the time, so an old message sent again is refused after 5 minutes.

```go
func handleShegerPay(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	signature := r.Header.Get("X-ShegerPay-Signature-V2")
	if err != nil || !shegerpay.VerifyWebhookSignature(string(body), signature, os.Getenv("SHEGERPAY_WEBHOOK_SECRET")) {
		http.Error(w, "wrong signature", http.StatusUnauthorized)
		return
	}
	var message struct {
		ID    string                 `json:"id"`
		Event string                 `json:"event"`
		Data  map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(body, &message); err != nil {
		http.Error(w, "not JSON", http.StatusBadRequest)
		return
	}
	if !alreadySeen(message.ID) { // your own list: the same message can come twice
		fmt.Println(message.Event, message.Data)
	}
	w.WriteHeader(http.StatusOK)
}
```

When a customer comes back from a payment link, check the address with the `webhook_secret` of that link:

```go
func paidOnReturn(r *http.Request, linkSecret string) bool {
	query := r.URL.Query()
	params := map[string]interface{}{}
	for name := range query {
		params[name] = query.Get(name)
	}
	return shegerpay.VerifyRedirectSignature(params, query.Get("signature"), linkSecret) && query.Get("status") == "paid"
}
```

## Errors

Every HTTP answer that is not 2xx is an `*shegerpay.APIError`. When we could not be reached, you get the error of `net/http`.

```go
_, err := client.Verify(shegerpay.VerifyParams{Provider: "cbe", TransactionID: "FT26062K7WMY", Amount: 500})
var apiErr *shegerpay.APIError
if errors.As(err, &apiErr) {
	fmt.Println(apiErr.StatusCode, apiErr.Code, apiErr.Message)
	if apiErr.StatusCode == 429 {
		time.Sleep(apiErr.RetryAfter)
	}
}
```

| HTTP | Meaning |
|---|---|
| 400 | Something is missing or written wrong, or we do not know this bank. |
| 401 | The key is missing, wrong or removed. |
| 402 | Your plan has no checks or links left. |
| 403 | This key may not do this, or not from this server. |
| 413 | The picture is bigger than 12 MB. |
| 422 | A field has the wrong form. |
| 429 | Too many requests. Wait as long as the error says. |
| 503 | We cannot read pictures right now. Try again, or send the number. |

Use the HTTP number and the code in your program, not the words. The words can change.

A request stops by itself after 60 seconds. To change that: `shegerpay.NewClient(key, shegerpay.WithTimeout(20*time.Second))`.

## Test keys

With a key that starts with `sk_test_` no bank is asked, and the number decides the answer:

| Number | Answer |
|---|---|
| Any number | confirmed |
| With `FAIL` in it | refused |
| With `PENDING` in it | waiting |

## What each bank needs

| Bank | Code | What to send |
|---|---|---|
| CBE | `cbe` | The number (`FT...`) or the receipt link from the SMS. For the number alone, first add your CBE account in the dashboard. |
| Telebirr | `telebirr` | The transaction number, 8 to 12 letters and numbers. |
| Bank of Abyssinia | `boa` | The number (`FT...`) or the receipt link, and always the payer's account number (`SenderAccount`). |
| Awash Bank | `awash` | The whole receipt link from the SMS. The number alone is refused. |
| CBE Birr | `cbebirr` | The receipt link, or the number together with the payer's phone (`PhoneNumber`). |
| eBirr Kaafi | `ebirr_kaafi` | The whole receipt link from the SMS. The number alone is refused. |
| eBirr Coop | `ebirr_coop` | The whole receipt link from the SMS. The number alone is refused. |

## Help

- Documentation: https://shegerpay.com/docs
- Email: support@shegerpay.com
- Telegram: https://t.me/shegerpay_0

MIT license.
