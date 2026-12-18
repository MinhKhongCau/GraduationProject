package payment

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strings"

	apppayment "payment-service/internal/application/payment"
	"payment-service/internal/infrastructure/http/response"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// SePayIPNConfig cấu hình xác thực IPN của SePay Payment Gateway.
type SePayIPNConfig struct {
	// SecretKey là "IPN Secret Key" khai báo ở my.sepay.vn > Cổng thanh toán > Cấu hình > IPN
	// (kiểu xác thực SECRET_KEY). Khác với merchant secret key dùng để ký form.
	SecretKey string
}

// WithSePayIPN bật endpoint IPN SePay. Không gọi (hoặc secret rỗng) thì endpoint trả 503.
func (h *Handler) WithSePayIPN(cfg SePayIPNConfig) *Handler {
	cfg.SecretKey = strings.TrimSpace(cfg.SecretKey)
	if cfg.SecretKey != "" {
		h.sepayIPN = &cfg
	}
	return h
}

var sePayCheckoutPage = template.Must(template.New("sepay-checkout").Parse(`<!DOCTYPE html>
<html lang="vi">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Đang chuyển tới SePay</title></head>
<body style="font-family:sans-serif;text-align:center;padding-top:15vh">
<form id="sepay-checkout" method="POST" action="{{.Action}}">
{{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
{{end}}<p>Đang chuyển tới trang thanh toán SePay…</p>
<noscript><button type="submit">Tiếp tục thanh toán</button></noscript>
</form>
<script>document.getElementById("sepay-checkout").submit();</script>
</body>
</html>`))

var sePayErrorPage = template.Must(template.New("sepay-error").Parse(`<!DOCTYPE html>
<html lang="vi">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Không thể thanh toán</title></head>
<body style="font-family:sans-serif;text-align:center;padding-top:15vh"><p>{{.}}</p></body>
</html>`))

// HandleSePayCheckout handles GET /api/v1/payments/sepay-checkout/:id
// @Summary      [PUBLIC] Open the SePay checkout page for a pending order
// @Description  payment_url of a SePay order points here. Returns an HTML page that auto-submits the signed form to SePay checkout/init. Role: Public (browser navigation, no JWT); only pending, unexpired SePay orders are accepted.
// @Tags         Payment Orders
// @Produce      html
// @Param        id   path      string  true  "Payment order ID"
// @Success      200  {string}  string  "Auto-submit HTML form"
// @Failure      404  {string}  string
// @Failure      409  {string}  string
// @Router       /payments/sepay-checkout/{id} [get]
func (h *Handler) HandleSePayCheckout(c *gin.Context) {
	sePayUsecase, ok := h.usecase.(apppayment.SePayUsecase)
	if !ok {
		renderSePayPage(c, http.StatusServiceUnavailable, sePayErrorPage, "Cổng thanh toán SePay chưa được bật.")
		return
	}
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		renderSePayPage(c, http.StatusNotFound, sePayErrorPage, "Không tìm thấy đơn thanh toán.")
		return
	}

	form, err := sePayUsecase.BuildCheckoutForm(c.Request.Context(), orderID)
	if err != nil {
		switch {
		case errors.Is(err, apppayment.ErrPaymentOrderNotFound):
			renderSePayPage(c, http.StatusNotFound, sePayErrorPage, "Không tìm thấy đơn thanh toán.")
		case errors.Is(err, apppayment.ErrPaymentOrderNotPayable):
			renderSePayPage(c, http.StatusConflict, sePayErrorPage, "Đơn thanh toán đã hết hạn hoặc đã được xử lý. Vui lòng quay lại ứng dụng và thử lại.")
		case errors.Is(err, apppayment.ErrCheckoutFormUnsupported):
			renderSePayPage(c, http.StatusServiceUnavailable, sePayErrorPage, "Cổng thanh toán SePay chưa được bật.")
		default:
			log.Printf("[sepay] build checkout form order=%s failed: %v", orderID, err)
			renderSePayPage(c, http.StatusInternalServerError, sePayErrorPage, "Không thể khởi tạo thanh toán, vui lòng thử lại sau.")
		}
		return
	}
	renderSePayPage(c, http.StatusOK, sePayCheckoutPage, form)
}

// HandleSePayReturn handles GET /api/v1/payments/sepay-return?order_id=
// @Summary      [PUBLIC] Get payment + booking status after returning from SePay
// @Description  The FE payment-result page polls this after SePay redirects back. If the order is still pending, payment-service asks the SePay REST API and settles the order when SePay reports it paid (same idempotent flow as the IPN). Role: Public (only SePay orders, looked up by unguessable order UUID).
// @Tags         Payment Orders
// @Produce      json
// @Param        order_id  query     string  true  "Payment order ID"
// @Success      200       {object}  response.Response{data=apppayment.PaymentReturnResult}
// @Failure      404       {object}  response.Response
// @Failure      503       {object}  response.Response
// @Router       /payments/sepay-return [get]
func (h *Handler) HandleSePayReturn(c *gin.Context) {
	sePayUsecase, ok := h.usecase.(apppayment.SePayUsecase)
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "SePay is unavailable", "sepay usecase is not configured")
		return
	}
	orderID, err := uuid.Parse(strings.TrimSpace(c.Query("order_id")))
	if err != nil {
		response.Error(c, http.StatusNotFound, "Payment order not found", "invalid order_id")
		return
	}
	result, err := sePayUsecase.GetSePayReturn(c.Request.Context(), orderID)
	if err != nil {
		if errors.Is(err, apppayment.ErrPaymentOrderNotFound) {
			response.Error(c, http.StatusNotFound, "Payment order not found", err.Error())
			return
		}
		response.Error(c, http.StatusInternalServerError, "Could not read payment status", err.Error())
		return
	}
	response.Success(c, "Payment status retrieved", result)
}

func renderSePayPage(c *gin.Context, status int, page *template.Template, data any) {
	var body bytes.Buffer
	if err := page.Execute(&body, data); err != nil {
		c.String(http.StatusInternalServerError, "render error")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(status, "text/html; charset=utf-8", body.Bytes())
}

// sePayText nhận giá trị JSON dạng chuỗi hoặc số (SePay gửi số tiền "50000.00" lẫn 50000).
type sePayText string

func (t *sePayText) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*t = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*t = sePayText(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*t = sePayText(number.String())
	return nil
}

// SePayIPNRequest là phần payload IPN SePay mà payment-service dùng.
type SePayIPNRequest struct {
	NotificationType string `json:"notification_type" example:"ORDER_PAID"`
	Order            struct {
		OrderID            sePayText `json:"order_id" swaggertype:"string" example:"NPSETVI00101000042R"`
		OrderStatus        sePayText `json:"order_status" swaggertype:"string" example:"CAPTURED"`
		OrderAmount        sePayText `json:"order_amount" swaggertype:"string" example:"350000.00"`
		OrderInvoiceNumber sePayText `json:"order_invoice_number" swaggertype:"string" example:"1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d_1766030130"`
	} `json:"order"`
	Transaction struct {
		TransactionID     sePayText `json:"transaction_id" swaggertype:"string" example:"68ba94ac80123"`
		TransactionStatus sePayText `json:"transaction_status" swaggertype:"string" example:"APPROVED"`
		TransactionAmount sePayText `json:"transaction_amount" swaggertype:"string" example:"350000"`
		TransactionDate   sePayText `json:"transaction_date" swaggertype:"string" example:"2026-12-18 10:15:30"`
	} `json:"transaction"`
}

// HandleSePayIPN handles POST /api/v1/payments/sepay-ipn
// @Summary      [PUBLIC/WEBHOOK] Receive SePay Payment Gateway IPN
// @Description  SePay calls this API after a successful payment (ORDER_PAID). The order is settled idempotently with the same flow as the VNPay IPN. Role: Public (no JWT; authenticated by the X-Secret-Key header).
// @Tags         Payment Orders
// @Accept       json
// @Produce      json
// @Param        X-Secret-Key  header    string           true  "SEPAY_IPN_SECRET_KEY"
// @Param        body          body      SePayIPNRequest  true  "SePay IPN"
// @Success      200           {object}  map[string]interface{}
// @Failure      400           {object}  map[string]interface{}
// @Failure      401           {object}  map[string]interface{}
// @Failure      500           {object}  map[string]interface{}
// @Failure      503           {object}  map[string]interface{}
// @Router       /payments/sepay-ipn [post]
func (h *Handler) HandleSePayIPN(c *gin.Context) {
	sePayUsecase, ok := h.usecase.(apppayment.SePayUsecase)
	if h.sepayIPN == nil || !ok {
		sePayReply(c, http.StatusServiceUnavailable, false, "SePay IPN is not configured")
		return
	}
	secret := strings.TrimSpace(c.GetHeader("X-Secret-Key"))
	if subtle.ConstantTimeCompare([]byte(secret), []byte(h.sepayIPN.SecretKey)) != 1 {
		sePayReply(c, http.StatusUnauthorized, false, "Unauthorized")
		return
	}

	var req SePayIPNRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		sePayReply(c, http.StatusBadRequest, false, "invalid payload: "+err.Error())
		return
	}

	outcome, err := sePayUsecase.ProcessSePayIPN(c.Request.Context(), req.toIPN())
	if err != nil {
		log.Printf("[sepay] ipn invoice=%s failed: %v", req.Order.OrderInvoiceNumber, err)
		status := http.StatusInternalServerError
		lowered := strings.ToLower(err.Error())
		switch {
		case errors.Is(err, apppayment.ErrInvalidSePayIPN), strings.Contains(lowered, "amount"):
			status = http.StatusBadRequest
		case strings.Contains(lowered, "not found"):
			status = http.StatusNotFound
		}
		sePayReply(c, status, false, err.Error())
		return
	}
	sePayReply(c, http.StatusOK, true, string(outcome))
}

func (req SePayIPNRequest) toIPN() apppayment.SePayIPN {
	return apppayment.SePayIPN{
		NotificationType:  req.NotificationType,
		InvoiceNumber:     string(req.Order.OrderInvoiceNumber),
		SePayOrderID:      string(req.Order.OrderID),
		OrderStatus:       string(req.Order.OrderStatus),
		OrderAmount:       string(req.Order.OrderAmount),
		TransactionID:     string(req.Transaction.TransactionID),
		TransactionStatus: string(req.Transaction.TransactionStatus),
		TransactionAmount: string(req.Transaction.TransactionAmount),
		TransactionDate:   string(req.Transaction.TransactionDate),
	}
}

func sePayReply(c *gin.Context, status int, success bool, message string) {
	c.JSON(status, gin.H{"success": success, "message": message})
}
