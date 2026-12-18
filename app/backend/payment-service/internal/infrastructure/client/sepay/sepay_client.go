// Package sepay là cổng SePay Payment Gateway (https://developer.sepay.vn/vi/cong-thanh-toan).
//
// Luồng: payment_url của order trỏ tới trang GET /api/v1/payments/sepay-checkout/{orderID} của
// payment-service; trang này tự POST form đã ký (HMAC-SHA256) tới SePay checkout/init. Sau khi
// thanh toán, SePay gọi IPN POST /api/v1/payments/sepay-ipn (header X-Secret-Key) để chốt order;
// trang payment-result gọi GET /api/v1/payments/sepay-return, nơi backend hỏi REST API SePay
// (order/detail/{invoice}) để chốt order khi IPN không tới được (localhost).
package sepay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	apppayment "payment-service/internal/application/payment"
	paymentdomain "payment-service/internal/domain/payment"
)

const (
	GatewayName           = paymentdomain.GatewaySePay
	SandboxCheckoutURL    = "https://pay-sandbox.sepay.vn/v1/checkout/init"
	ProductionCheckoutURL = "https://pay.sepay.vn/v1/checkout/init"
	SandboxAPIURL         = "https://pgapi-sandbox.sepay.vn/v1"
	ProductionAPIURL      = "https://pgapi.sepay.vn/v1"
)

// signedFields là danh sách và thứ tự field SePay dùng để ký (theo tài liệu/SDK chính thức).
var signedFields = []string{
	"order_amount", "merchant", "currency", "operation", "order_description",
	"order_invoice_number", "customer_id", "payment_method", "success_url", "error_url", "cancel_url",
}

type Config struct {
	MerchantID string
	SecretKey  string
	// PaymentMethod restricts checkout to a single SePay method when configured.
	PaymentMethod string
	// CheckoutURL: endpoint checkout/init (sandbox hoặc production).
	CheckoutURL string
	// CheckoutPageBaseURL: URL public (qua Kong) của trang tự submit form, không có "/" cuối,
	// ví dụ http://localhost:8000/api/v1/payments/sepay-checkout.
	CheckoutPageBaseURL string
	// APIURL: REST API SePay gồm "/v1" (sandbox hoặc production), dùng để tra trạng thái đơn.
	APIURL string
	// ReturnURL (tuỳ chọn): trang FE SePay đưa trình duyệt về sau khi thanh toán / lỗi / huỷ;
	// được gắn ?order_id=...&gateway=SEPAY&sepay_result=success|error|cancel.
	ReturnURL string
	// HTTPClient (tuỳ chọn) cho REST API; mặc định timeout 10 giây.
	HTTPClient *http.Client
}

type Client struct {
	cfg Config
}

func NewClient(cfg Config) *Client {
	cfg.MerchantID = strings.TrimSpace(cfg.MerchantID)
	cfg.SecretKey = strings.TrimSpace(cfg.SecretKey)
	cfg.CheckoutURL = strings.TrimSpace(cfg.CheckoutURL)
	if cfg.CheckoutURL == "" {
		cfg.CheckoutURL = SandboxCheckoutURL
	}
	cfg.CheckoutPageBaseURL = strings.TrimRight(strings.TrimSpace(cfg.CheckoutPageBaseURL), "/")
	cfg.APIURL = strings.TrimRight(strings.TrimSpace(cfg.APIURL), "/")
	if cfg.APIURL == "" {
		cfg.APIURL = SandboxAPIURL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{cfg: cfg}
}

// GatewayName được lưu vào payment_orders.gateway.
func (c *Client) GatewayName() string { return GatewayName }

// GeneratePaymentURL trả về trang checkout của payment-service; FE redirect tới đây như VNPay.
func (c *Client) GeneratePaymentURL(txnRef string, amount int64, ipAddr, desc string, createdAt, expiresAt int64) string {
	return c.cfg.CheckoutPageBaseURL + "/" + url.PathEscape(txnRef)
}

// VerifyChecksum luôn false: SePay không dùng chữ ký vnp_SecureHash, nên endpoint vnpay-ipn /
// vnpay-return từ chối mọi request khi đang dùng SePay.
func (c *Client) VerifyChecksum(map[string][]string) bool { return false }

// CheckoutForm dựng form POST tới SePay checkout/init kèm chữ ký.
func (c *Client) CheckoutForm(order apppayment.CheckoutOrder) (*apppayment.CheckoutForm, error) {
	if c.cfg.MerchantID == "" || c.cfg.SecretKey == "" {
		return nil, errors.New("sepay merchant id and secret key are required")
	}
	if order.Amount <= 0 {
		return nil, errors.New("sepay order amount must be greater than zero")
	}
	orderID := order.OrderID.String()
	values := map[string]string{
		"order_amount":         strconv.FormatInt(order.Amount, 10),
		"merchant":             c.cfg.MerchantID,
		"currency":             "VND",
		"operation":            "PURCHASE",
		"order_description":    order.Description,
		"order_invoice_number": paymentdomain.SePayInvoiceNumber(order.OrderID),
		"payment_method":       c.cfg.PaymentMethod,
		"success_url":          returnURL(c.cfg.ReturnURL, orderID, "success"),
		"error_url":            returnURL(c.cfg.ReturnURL, orderID, "error"),
		"cancel_url":           returnURL(c.cfg.ReturnURL, orderID, "cancel"),
	}

	fields := make([]apppayment.FormField, 0, len(signedFields)+1)
	for _, name := range signedFields {
		if value := values[name]; value != "" {
			fields = append(fields, apppayment.FormField{Name: name, Value: value})
		}
	}
	fields = append(fields, apppayment.FormField{Name: "signature", Value: Sign(values, c.cfg.SecretKey)})
	return &apppayment.CheckoutForm{Action: c.cfg.CheckoutURL, Fields: fields}, nil
}

// Sign tính chữ ký SePay: các field trong signedFields theo đúng thứ tự, bỏ field rỗng/"0",
// nối "field=value" bằng ",", HMAC-SHA256 với secret key, mã hoá base64.
func Sign(values map[string]string, secretKey string) string {
	parts := make([]string, 0, len(signedFields))
	for _, name := range signedFields {
		value := values[name]
		if value == "" || value == "0" {
			continue
		}
		parts = append(parts, name+"="+value)
	}
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte(strings.Join(parts, ",")))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func returnURL(rawURL, orderID, result string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	query := parsed.Query()
	query.Set("order_id", orderID)
	query.Set("gateway", GatewayName)
	query.Set("sepay_result", result)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// LookupSePayOrder gọi GET {APIURL}/order/detail/{invoice} (Basic merchant_id:secret_key, theo SDK
// chính thức sepay-pg-node/php). Trả nil, nil khi SePay chưa có đơn (404). Tài liệu không mô tả
// schema response nên đọc mềm: đơn nằm ở "data" (hoặc gốc), giao dịch ở "transactions"/"transaction".
func (c *Client) LookupSePayOrder(ctx context.Context, invoiceNumber string) (*apppayment.SePayRemoteOrder, error) {
	if c.cfg.MerchantID == "" || c.cfg.SecretKey == "" {
		return nil, errors.New("sepay merchant id and secret key are required")
	}
	endpoint := c.cfg.APIURL + "/order/detail/" + url.PathEscape(invoiceNumber)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.cfg.MerchantID, c.cfg.SecretKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sepay order detail request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read sepay order detail: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sepay order detail returned HTTP %d: %s", resp.StatusCode, truncateBody(body))
	}
	return parseOrderDetail(body)
}

func parseOrderDetail(body []byte) (*apppayment.SePayRemoteOrder, error) {
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return nil, fmt.Errorf("decode sepay order detail: %w", err)
	}
	order := root
	if data, ok := root["data"].(map[string]any); ok {
		order = data
	}
	if nested, ok := order["order"].(map[string]any); ok {
		for key, value := range order {
			if _, exists := nested[key]; !exists {
				nested[key] = value
			}
		}
		order = nested
	}
	result := &apppayment.SePayRemoteOrder{
		SePayOrderID: text(order["order_id"]),
		OrderStatus:  text(order["order_status"]),
		OrderAmount:  text(order["order_amount"]),
	}
	if txn := pickTransaction(order); txn != nil {
		result.TransactionID = text(txn["transaction_id"])
		result.TransactionStatus = text(txn["transaction_status"])
		result.TransactionAmount = text(txn["transaction_amount"])
		result.TransactionDate = text(txn["transaction_date"])
	}
	return result, nil
}

// pickTransaction ưu tiên giao dịch APPROVED, nếu không có thì lấy giao dịch đầu tiên.
func pickTransaction(order map[string]any) map[string]any {
	var candidates []map[string]any
	if list, ok := order["transactions"].([]any); ok {
		for _, item := range list {
			if txn, ok := item.(map[string]any); ok {
				candidates = append(candidates, txn)
			}
		}
	}
	if txn, ok := order["transaction"].(map[string]any); ok {
		candidates = append(candidates, txn)
	}
	for _, txn := range candidates {
		if strings.EqualFold(text(txn["transaction_status"]), "APPROVED") {
			return txn
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return nil
}

func text(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	default:
		return fmt.Sprint(typed)
	}
}

func truncateBody(body []byte) string {
	const max = 300
	if len(body) > max {
		return string(body[:max]) + "..."
	}
	return string(body)
}
