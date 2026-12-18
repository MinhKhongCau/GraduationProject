"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { CheckCircle2, Clock, XCircle } from "lucide-react";
import { paymentApi } from "@/api";
import { buttonClasses, Card, Spinner } from "@/components/ui";
import { ROUTES } from "@/constants";
import type { PaymentReturnResult } from "@/types";

const POLL_INTERVAL_MS = 2000;
const MAX_POLLS = 10;
/** SePay confirms asynchronously (IPN or REST check), so a pending order is polled for ~30s. */
const MAX_SEPAY_PENDING_POLLS = 15;

/** sepay_result appended to SEPAY_RETURN_URL by payment-service: success | error | cancel. */
type SePayRedirectResult = "success" | "error" | "cancel";

interface PaymentLink {
  /** Loads payment + booking status; may settle the order server-side. */
  load: () => Promise<PaymentReturnResult>;
  /** SePay only: why SePay sent the browser back. */
  sePayResult?: SePayRedirectResult;
}

type ViewState =
  | { kind: "loading" }
  | {
      kind: "result";
      result: PaymentReturnResult;
      waitingForBooking: boolean;
      waitingForPayment: boolean;
      sePayResult?: SePayRedirectResult;
    }
  | { kind: "error"; message: string };

/**
 * VNPay appends vnp_* parameters (signed, verified server-side). SePay redirects to
 * SEPAY_RETURN_URL with ?order_id=...&gateway=SEPAY&sepay_result=..., and the page polls
 * payment-service, which checks SePay before answering.
 */
function readPaymentLink(rawQuery: string): PaymentLink | null {
  const params = new URLSearchParams(rawQuery);
  if (params.has("vnp_TxnRef")) {
    return { load: () => paymentApi.verifyVNPayReturn(rawQuery) };
  }
  const orderId = params.get("order_id");
  if (params.get("gateway") === "SEPAY" && orderId) {
    const result = params.get("sepay_result");
    return {
      load: () => paymentApi.getSePayReturn(orderId),
      sePayResult: result === "success" || result === "error" || result === "cancel" ? result : undefined,
    };
  }
  return null;
}

/** SePay: keep polling a pending order unless the patient cancelled or the payment errored. */
function isPaymentPending(result: PaymentReturnResult, link: PaymentLink): boolean {
  return (
    result.paymentStatus === "PENDING" &&
    link.sePayResult !== undefined &&
    link.sePayResult !== "cancel" &&
    link.sePayResult !== "error"
  );
}

/** Booking confirmation is asynchronous (outbox → gRPC/RabbitMQ), so keep polling while it is pending. */
function isBookingPending(result: PaymentReturnResult): boolean {
  return (
    result.paymentStatus === "SUCCESS" &&
    !!result.appointmentId &&
    (result.bookingStatus === "PENDING_PAYMENT" || result.bookingStatus === "UNKNOWN")
  );
}

/**
 * Browser redirect target of the payment gateways (VNP_RETURN_URL / SEPAY_RETURN_URL).
 * VNPay: the query string is forwarded to payment-service, which verifies vnp_SecureHash, settles
 * the order (idempotent, same logic as the IPN) and reports payment + booking status.
 * SePay: payment-service is polled by order id; it settles the order once SePay reports it paid.
 */
export default function PaymentResultPage() {
  const [state, setState] = useState<ViewState>({ kind: "loading" });

  useEffect(() => {
    // Raw query string: VNPay's signature covers these exact parameters.
    const link = readPaymentLink(window.location.search);
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const verify = async (attempt: number) => {
      if (!link) {
        setState({ kind: "error", message: "No payment information was found in this link." });
        return;
      }
      try {
        const result = await link.load();
        if (cancelled) return;
        const waitingForPayment = isPaymentPending(result, link) && attempt < MAX_SEPAY_PENDING_POLLS;
        const waitingForBooking = isBookingPending(result) && attempt < MAX_POLLS;
        setState({ kind: "result", result, waitingForBooking, waitingForPayment, sePayResult: link.sePayResult });
        if (waitingForBooking || waitingForPayment) {
          timer = setTimeout(() => void verify(attempt + 1), POLL_INTERVAL_MS);
        }
      } catch {
        if (cancelled) return;
        setState({
          kind: "error",
          message: "We could not verify this payment. Please check My Bookings for the latest status.",
        });
      }
    };

    void verify(1);
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
    };
  }, []);

  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-4 bg-surface p-6 text-center">
      <Card className="flex w-full max-w-md flex-col items-center gap-4 p-6 sm:p-8">
        <ResultContent state={state} />
        <Link href={ROUTES.PATIENT.MY_BOOKINGS} className={buttonClasses("primary", "md")}>
          Go to My Bookings
        </Link>
      </Card>
    </div>
  );
}

function ResultContent({ state }: { state: ViewState }) {
  if (state.kind === "loading") {
    return (
      <>
        <Spinner className="h-10 w-10" />
        <h1 className="text-2xl font-bold text-foreground">Verifying your payment…</h1>
      </>
    );
  }

  if (state.kind === "error") {
    return (
      <>
        <StatusIcon tone="danger" />
        <h1 className="text-2xl font-bold text-foreground">Payment could not be verified</h1>
        <p className="text-sm text-muted-foreground">{state.message}</p>
      </>
    );
  }

  const { result, waitingForBooking, waitingForPayment, sePayResult } = state;
  const amount = `${result.amountVnd.toLocaleString("vi-VN")} đ`;

  if (result.paymentStatus === "SUCCESS") {
    const confirmed = result.bookingStatus === "CONFIRMED" || result.bookingStatus === "COMPLETED";
    const bookingProblem = result.bookingStatus === "CANCELLED";
    return (
      <>
        <StatusIcon tone={bookingProblem ? "warning" : "success"} />
        <h1 className="text-2xl font-bold text-foreground">Payment successful</h1>
        <p className="text-sm text-muted-foreground">
          Your payment of {amount} was received.{" "}
          {!result.appointmentId
            ? ""
            : confirmed
              ? "Your booking is confirmed."
              : bookingProblem
                ? "Your booking could not be confirmed because it was no longer available. Our team will refund this payment."
                : waitingForBooking
                  ? "Confirming your booking…"
                  : "Your booking is still being confirmed — check My Bookings in a moment."}
        </p>
        {waitingForBooking && <Spinner className="h-6 w-6" />}
        <OrderReference result={result} />
      </>
    );
  }

  if (result.paymentStatus === "PENDING" && (sePayResult === "cancel" || sePayResult === "error")) {
    return (
      <>
        <StatusIcon tone="danger" />
        <h1 className="text-2xl font-bold text-foreground">Payment not completed</h1>
        <p className="text-sm text-muted-foreground">
          {sePayResult === "cancel" ? "You cancelled the payment." : "The payment was not successful."} No money
          was charged. Your booking is still on hold — you can pay again from My Bookings before it expires.
        </p>
        <OrderReference result={result} />
      </>
    );
  }

  if (result.paymentStatus === "PENDING") {
    return (
      <>
        <StatusIcon tone="warning" />
        <h1 className="text-2xl font-bold text-foreground">Payment is being processed</h1>
        <p className="text-sm text-muted-foreground">
          {waitingForPayment
            ? "Waiting for the payment gateway to confirm your payment…"
            : "We have not received the final result from the payment gateway yet. Check My Bookings in a few minutes."}
        </p>
        {waitingForPayment && <Spinner className="h-6 w-6" />}
        <OrderReference result={result} />
      </>
    );
  }

  return (
    <>
      <StatusIcon tone="danger" />
      <h1 className="text-2xl font-bold text-foreground">Payment not completed</h1>
      <p className="text-sm text-muted-foreground">
        {result.paymentStatus === "EXPIRED"
          ? "This payment link expired before the payment was completed."
          : result.responseCode === "24"
            ? "You cancelled the payment."
            : "The payment was not successful."}{" "}
        {result.appointmentId && result.bookingStatus === "CANCELLED"
          ? "The time slot has been released — please book again."
          : "No money was charged for this order."}
      </p>
      <OrderReference result={result} />
    </>
  );
}

function StatusIcon({ tone }: { tone: "success" | "warning" | "danger" }) {
  if (tone === "success") {
    return (
      <span className="flex h-16 w-16 items-center justify-center rounded-full bg-success-soft">
        <CheckCircle2 className="h-9 w-9 text-success" aria-hidden="true" />
      </span>
    );
  }
  if (tone === "warning") {
    return (
      <span className="flex h-16 w-16 items-center justify-center rounded-full bg-warning-soft">
        <Clock className="h-9 w-9 text-warning" aria-hidden="true" />
      </span>
    );
  }
  return (
    <span className="flex h-16 w-16 items-center justify-center rounded-full bg-danger-soft">
      <XCircle className="h-9 w-9 text-danger" aria-hidden="true" />
    </span>
  );
}

function OrderReference({ result }: { result: PaymentReturnResult }) {
  return (
    <p className="text-xs text-muted-foreground">
      Order {result.orderId}
      {result.gatewayTxnRef ? ` · Ref ${result.gatewayTxnRef}` : ""}
    </p>
  );
}
