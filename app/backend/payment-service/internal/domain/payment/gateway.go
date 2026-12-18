package payment

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// Giá trị payment_orders.gateway của các cổng thanh toán.
const (
	GatewayVNPay = "VNPAY"
	GatewaySePay = "SEPAY"
)

// SePayInvoiceNumber tạo order_invoice_number gửi SePay: 32 ký tự hex của order ID (chỉ chữ số,
// không dấu "-"). Cố định theo order nên tra lại được bằng REST API order/detail/{invoice};
// SePay cho phép khởi tạo lại form với cùng invoice khi bệnh nhân bấm thanh toán lại.
func SePayInvoiceNumber(orderID uuid.UUID) string {
	return hex.EncodeToString(orderID[:])
}

// OrderIDFromSePayInvoice lấy lại order ID từ order_invoice_number trong IPN (chấp nhận cả dạng
// có hậu tố "_..." của bản đầu).
func OrderIDFromSePayInvoice(invoice string) (uuid.UUID, error) {
	orderPart, _, _ := strings.Cut(strings.TrimSpace(invoice), "_")
	if len(orderPart) != 32 {
		return uuid.Nil, errors.New("invalid sepay invoice number")
	}
	orderID, err := uuid.Parse(orderPart)
	if err != nil {
		return uuid.Nil, errors.New("invalid sepay invoice number")
	}
	return orderID, nil
}
