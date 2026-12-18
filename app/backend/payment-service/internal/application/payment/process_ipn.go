package payment

import (
	"context"
	"errors"
	"fmt"
	"log"
	paymentdomain "payment-service/internal/domain/payment"

	"github.com/google/uuid"
)

func (u *paymentUsecase) ProcessIPN(ctx context.Context, params map[string][]string) (bool, error) {
	// 1. VNPay IPN must always be authenticated by secure hash.
	if len(params["vnp_SecureHash"]) == 0 || params["vnp_SecureHash"][0] == "" {
		log.Println("VNPay IPN missing secure hash")
		return false, errors.New("missing vnp_SecureHash")
	}
	if !u.vnpayClient.VerifyChecksum(params) {
		log.Println("VNPay IPN checksum verification failed")
		return false, errors.New("invalid checksum")
	}

	// 2. TrÃ­ch xuáº¥t thÃ´ng tin giao dá»‹ch
	vnpTxnRef := ""
	if len(params["vnp_TxnRef"]) > 0 {
		vnpTxnRef = params["vnp_TxnRef"][0]
	}
	if vnpTxnRef == "" {
		return false, errors.New("missing vnp_TxnRef")
	}

	orderID, err := uuid.Parse(vnpTxnRef)
	if err != nil {
		return false, errors.New("invalid order uuid format")
	}

	vnpAmount, err := paymentdomain.ParseVNPayAmount(params)
	if err != nil {
		return false, err
	}

	vnpResponseCode := ""
	if len(params["vnp_ResponseCode"]) > 0 {
		vnpResponseCode = params["vnp_ResponseCode"][0]
	}
	if vnpResponseCode == "" {
		return false, errors.New("missing vnp_ResponseCode")
	}

	vnpTxnNo := ""
	if len(params["vnp_TransactionNo"]) > 0 {
		vnpTxnNo = params["vnp_TransactionNo"][0]
	}
	vnpTransactionStatus := firstIPNValue(params, "vnp_TransactionStatus")
	vnpPaymentDate := firstIPNValue(params, "vnp_PayDate")
	evidence := gatewayIPNEvidence{
		OrderReference:    orderID.String(),
		TransactionNumber: vnpTxnNo,
		ResponseCode:      vnpResponseCode,
		TransactionStatus: vnpTransactionStatus,
		PaymentDate:       vnpPaymentDate,
	}

	return u.settleGatewayCallback(ctx, orderID, vnpAmount, vnpResponseCode == "00", evidence)
}

// settleGatewayCallback chốt một order theo kết quả cổng thanh toán đã được xác thực
// (VNPay IPN/return, SePay webhook...). Dùng chung để mọi cổng đi qua cùng một luồng:
// kiểm tra số tiền, chống replay, duplicate capture, escrow ví hệ thống và outbox event.
// captured=true nghĩa là cổng xác nhận đã thu tiền thành công.
func (u *paymentUsecase) settleGatewayCallback(ctx context.Context, orderID uuid.UUID, paidAmount int64, captured bool, evidence gatewayIPNEvidence) (bool, error) {
	txnNo := evidence.TransactionNumber

	// 3. Tiáº¿n hÃ nh cáº­p nháº­t Database
	var alreadyProcessed bool
	var appointmentID *uuid.UUID
	err := u.uow.WithinTx(ctx, func(tx Tx) error {
		order, appointmentOrders, err := loadOrderForIPN(ctx, tx, orderID)
		if err != nil {
			return err
		}
		if order.AppointmentID != nil {
			value := *order.AppointmentID
			appointmentID = &value
		}

		if order.Status == paymentdomain.OrderStatusSuccess || order.Status == paymentdomain.OrderStatusFailed {
			alreadyProcessed = true
			return nil
		}
		if order.Status != paymentdomain.OrderStatusPending && order.Status != paymentdomain.OrderStatusExpired {
			alreadyProcessed = true
			return nil
		}

		if order.GrossAmount.Int64() != paidAmount {
			return errors.New("amount mismatch")
		}
		locallyExpired := order.Status == paymentdomain.OrderStatusExpired ||
			(order.Status == paymentdomain.OrderStatusPending && paymentdomain.IsOrderExpired(u.clock(), order.ExpiresAt))
		if locallyExpired && !captured {
			if order.Status == paymentdomain.OrderStatusPending {
				order.Status = paymentdomain.OrderStatusExpired
				if err := tx.UpdateOrder(ctx, order); err != nil {
					return err
				}
			}
			alreadyProcessed = true
			return nil
		}

		if captured && order.AppointmentID != nil {
			for i := range appointmentOrders {
				other := &appointmentOrders[i]
				if other.ID != order.ID && other.Status == paymentdomain.OrderStatusSuccess {
					if txnNo != "" {
						existing, lookupErr := tx.GetGatewayTxnRef(ctx, txnNo)
						if lookupErr != nil && !errors.Is(lookupErr, ErrTxRecordNotFound) {
							return lookupErr
						}
						if lookupErr == nil && existing.ID != order.ID {
							alreadyProcessed = true
							return nil
						}
					}
					paidAt := u.clock().UnixMilli()
					if err := recordDuplicateCapture(ctx, tx, order, evidence, paidAt); err != nil {
						return err
					}
					alreadyProcessed = true
					return nil
				}
			}
		}

		// Replay attack check for orders that are still eligible for normal settlement.
		if txnNo != "" {
			existing, err := tx.GetGatewayTxnRef(ctx, txnNo)
			if err != nil {
				if !errors.Is(err, ErrTxRecordNotFound) {
					return err
				}
			} else if existing.ID != order.ID {
				return errors.New("replay attack: transaction reference already processed")
			}
		}

		paidAt := u.clock().UnixMilli()
		if captured {
			if order.AppointmentID != nil {
				if err := tx.ExpireOtherPendingOrders(ctx, *order.AppointmentID, order.ID); err != nil {
					return err
				}
			}
			order.Status = paymentdomain.OrderStatusSuccess
			order.GatewayCaptureStatus = paymentdomain.GatewayCaptureSucceeded
			order.FulfillmentStatus = paymentdomain.FulfillmentPending
			order.PaidAt = &paidAt
			order.GatewayTxnRef = txnNo
			applyGatewayEvidence(order, evidence)

			if err := tx.UpdateOrder(ctx, order); err != nil {
				return err
			}

			// Toàn bộ tiền bệnh nhân trả được giữ ở ví hệ thống (Pending). Chuyên gia chỉ nhận
			// net_amount khi buổi tư vấn hoàn tất (xem SettleCompletedSession).
			escrowKey := systemEscrowKey(order.ID)
			err = tx.CreditWalletPending(ctx, u.systemWalletUserID, order.GrossAmount, order.ID, escrowKey)
			if err != nil {
				return fmt.Errorf("system wallet credit failed: %w", err)
			}

			// LÆ°u Outbox event: thÃ´ng bÃ¡o Booking Service xÃ¡c nháº­n lá»‹ch háº¹n.
			// Chá»‰ emit náº¿u order nÃ y cÃ³ appointment_id.
			if order.AppointmentID != nil {
				bookingPayload, _ := paymentdomain.BookingOutboxPayload(order.AppointmentID.String(), order.ID.String(), "SUCCESS")
				bookingOutbox := &paymentdomain.OutboxEvent{
					AggregateType: "PAYMENT_ORDER",
					AggregateID:   order.ID,
					EventType:     "booking.appointment.confirm",
					Payload:       bookingPayload,
					Published:     false,
				}
				if err := tx.SaveOutboxEvent(ctx, bookingOutbox); err != nil {
					return err
				}
			}
			if err := savePaymentStatusEvent(ctx, tx, order, paymentdomain.PaymentSucceededEvent); err != nil {
				return err
			}

		} else {
			order.Status = paymentdomain.OrderStatusFailed
			order.GatewayCaptureStatus = paymentdomain.GatewayCaptureFailed
			order.FulfillmentStatus = paymentdomain.FulfillmentPending
			applyGatewayEvidence(order, evidence)
			if err := tx.UpdateOrder(ctx, order); err != nil {
				return err
			}

			if order.AppointmentID != nil {
				bookingPayload, _ := paymentdomain.BookingOutboxPayload(order.AppointmentID.String(), order.ID.String(), "FAILED")
				bookingOutbox := &paymentdomain.OutboxEvent{
					AggregateType: "PAYMENT_ORDER",
					AggregateID:   order.ID,
					EventType:     "booking.appointment.fail",
					Payload:       bookingPayload,
					Published:     false,
				}
				if err := tx.SaveOutboxEvent(ctx, bookingOutbox); err != nil {
					return err
				}
			}
			if err := savePaymentStatusEvent(ctx, tx, order, paymentdomain.PaymentFailedEvent); err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		if errors.Is(err, ErrAppointmentAlreadyPaid) && appointmentID != nil {
			recorded, recordErr := u.recordConcurrentDuplicateCapture(ctx, orderID, *appointmentID, evidence)
			if recordErr != nil {
				return false, recordErr
			}
			if recorded {
				return true, nil
			}
		}
		return false, err
	}

	return alreadyProcessed, nil
}

func (u *paymentUsecase) recordConcurrentDuplicateCapture(ctx context.Context, orderID, appointmentID uuid.UUID, evidence gatewayIPNEvidence) (bool, error) {
	var recorded bool
	err := u.uow.WithinTx(ctx, func(tx Tx) error {
		orders, err := tx.ListOrdersForAppointmentForUpdate(ctx, appointmentID)
		if err != nil {
			return err
		}
		var order *paymentdomain.PaymentOrder
		winnerExists := false
		for i := range orders {
			candidate := &orders[i]
			if candidate.ID == orderID {
				order = candidate
			} else if candidate.Status == paymentdomain.OrderStatusSuccess {
				winnerExists = true
			}
		}
		if order == nil || !winnerExists {
			return ErrAppointmentAlreadyPaid
		}
		if evidence.TransactionNumber != "" {
			existing, lookupErr := tx.GetGatewayTxnRef(ctx, evidence.TransactionNumber)
			if lookupErr != nil && !errors.Is(lookupErr, ErrTxRecordNotFound) {
				return lookupErr
			}
			if lookupErr == nil && existing.ID != order.ID {
				recorded = true
				return nil
			}
		}
		recorded = true
		return recordDuplicateCapture(ctx, tx, order, evidence, u.clock().UnixMilli())
	})
	return recorded, err
}

type gatewayIPNEvidence struct {
	OrderReference    string
	TransactionNumber string
	ResponseCode      string
	TransactionStatus string
	PaymentDate       string
}

func recordDuplicateCapture(ctx context.Context, tx Tx, order *paymentdomain.PaymentOrder, evidence gatewayIPNEvidence, paidAt int64) error {
	if order.AppointmentID == nil {
		return errors.New("duplicate gateway capture has no appointment")
	}
	caseTimestamp := paidAt
	alreadyRecorded := order.GatewayCaptureStatus == paymentdomain.GatewayCaptureDuplicate && order.GatewayTxnRef == evidence.TransactionNumber
	if alreadyRecorded {
		if order.PaidAt != nil {
			caseTimestamp = *order.PaidAt
		}
	} else {
		if order.Status == paymentdomain.OrderStatusPending {
			order.Status = paymentdomain.OrderStatusExpired
		}
		order.GatewayCaptureStatus = paymentdomain.GatewayCaptureDuplicate
		order.FulfillmentStatus = paymentdomain.FulfillmentRefundRequired
		order.GatewayTxnRef = evidence.TransactionNumber
		applyGatewayEvidence(order, evidence)
		order.PaidAt = &paidAt
		if err := tx.UpdateOrder(ctx, order); err != nil {
			return err
		}
	}

	plan := paymentdomain.PlanDuplicateGatewayCapture()
	compensationCase := &paymentdomain.PaymentCompensationCase{
		ID:                       uuid.New(),
		PaymentOrderID:           order.ID,
		AppointmentID:            *order.AppointmentID,
		Type:                     plan.Type,
		Status:                   plan.Status,
		ReasonCode:               plan.ReasonCode,
		SafeReason:               plan.SafeReason,
		GatewayOrderReference:    evidence.OrderReference,
		GatewayTransactionNumber: order.GatewayTxnRef,
		GatewayResponseCode:      order.GatewayResponseCode,
		GatewayTransactionStatus: order.GatewayTransactionStatus,
		GatewayPaymentDate:       order.GatewayPaymentDate,
		AmountVND:                order.GrossAmount,
		CreatedAt:                caseTimestamp,
		UpdatedAt:                caseTimestamp,
	}
	return tx.SaveCompensationCase(ctx, compensationCase)
}

// savePaymentStatusEvent lưu event fact payment.succeeded / payment.failed vào outbox
// (cùng transaction với cập nhật order) để publisher đẩy lên RabbitMQ.
func savePaymentStatusEvent(ctx context.Context, tx Tx, order *paymentdomain.PaymentOrder, eventType string) error {
	payload, err := paymentdomain.PaymentStatusOutboxPayload(order)
	if err != nil {
		return fmt.Errorf("encode payment status event: %w", err)
	}
	return tx.SaveOutboxEvent(ctx, &paymentdomain.OutboxEvent{
		AggregateType: "PAYMENT_ORDER",
		AggregateID:   order.ID,
		EventType:     eventType,
		Payload:       payload,
		Published:     false,
	})
}

func applyGatewayEvidence(order *paymentdomain.PaymentOrder, evidence gatewayIPNEvidence) {
	order.GatewayTxnRef = evidence.TransactionNumber
	order.GatewayResponseCode = evidence.ResponseCode
	order.GatewayTransactionStatus = evidence.TransactionStatus
	order.GatewayPaymentDate = evidence.PaymentDate
}

func firstIPNValue(params map[string][]string, key string) string {
	if len(params[key]) == 0 {
		return ""
	}
	return params[key][0]
}

func loadOrderForIPN(ctx context.Context, tx Tx, orderID uuid.UUID) (*paymentdomain.PaymentOrder, []paymentdomain.PaymentOrder, error) {
	order, err := tx.GetOrder(ctx, orderID)
	if err != nil {
		return nil, nil, err
	}
	if order.AppointmentID == nil {
		locked, err := tx.GetOrderForUpdate(ctx, orderID)
		return locked, nil, err
	}

	orders, err := tx.ListOrdersForAppointmentForUpdate(ctx, *order.AppointmentID)
	if err != nil {
		return nil, nil, err
	}
	for i := range orders {
		if orders[i].ID == orderID {
			return &orders[i], orders, nil
		}
	}
	return nil, nil, ErrTxRecordNotFound
}
