package main

import (
	"context"
	"log"
	"os"
	"time"

	"payment-service/config"
	apppayment "payment-service/internal/application/payment"
	appwallet "payment-service/internal/application/wallet"
	appwithdrawal "payment-service/internal/application/withdrawal"
	"payment-service/internal/infrastructure/client/bookinggrpc"
	"payment-service/internal/infrastructure/client/bookingrest"
	"payment-service/internal/infrastructure/client/internalauth"
	"payment-service/internal/infrastructure/client/profilegrpc"
	paymentgrpc "payment-service/internal/infrastructure/grpc"
	paymentHandler "payment-service/internal/infrastructure/http/handlers/payment"
	walletHandler "payment-service/internal/infrastructure/http/handlers/wallet"
	withdrawalHandler "payment-service/internal/infrastructure/http/handlers/withdrawal"
	"payment-service/internal/infrastructure/http/middleware"
	"payment-service/internal/infrastructure/http/routes"
	"payment-service/internal/infrastructure/messaging"
	"payment-service/internal/infrastructure/persistence/repository"

	_ "payment-service/docs" // Import swagger docs

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// @title Payment Service API
// @version 1.0
// @description Hệ thống thanh toán và ví điện tử - MindCare
// @BasePath /api/v1
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	// 1. Load Cấu hình & Biến môi trường
	config.LoadConfig()

	// 1.1 Cache RSA Public Key từ Auth Service (dùng để verify JWT user và internal JWT)
	internalauth.InitPublicKey(config.AppConfig.AuthServiceInternalURL)

	// 1.2 Khởi tạo TokenManager nội bộ — dùng để GỌI sang service khác
	// TokenManager được lưu lại để inject vào BookingServiceClient
	tokenManager := internalauth.NewTokenManager(
		config.AppConfig.AuthServiceInternalURL,
		config.AppConfig.InternalClientID,
		config.AppConfig.InternalClientSecret,
	)
	log.Printf("🔐 Internal M2M auth initialized for client: %s", config.AppConfig.InternalClientID)

	// 1.3 Khởi tạo BookingServiceClient: kết quả thanh toán + trạng thái lịch hẹn đi qua gRPC,
	// kiểm tra điều kiện thanh toán (eligibility) vẫn dùng REST.
	bookingRestClient := bookingrest.NewRestBookingClient(
		config.AppConfig.BookingServiceInternalURL,
		tokenManager,
	)
	bookingSvcClient, err := bookinggrpc.New(config.AppConfig.BookingGRPCAddr, tokenManager, bookingRestClient)
	if err != nil {
		log.Fatalf("Failed to init booking gRPC client: %v", err)
	}
	defer bookingSvcClient.Close()
	log.Printf("🛰️  Booking gRPC client target: %s", config.AppConfig.BookingGRPCAddr)

	// 1.4 profile-service gRPC: danh sách chuyên gia mà Admin quản lý (Admin đã duyệt chuyên gia)
	profileClient, err := profilegrpc.New(config.AppConfig.ProfileGRPCAddr)
	if err != nil {
		log.Fatalf("Failed to init profile gRPC client: %v", err)
	}
	defer profileClient.Close()
	log.Printf("🛰️  Profile gRPC client target: %s", config.AppConfig.ProfileGRPCAddr)

	// 2. Kết nối CSDL & Chạy Migration
	config.ConnectDB()

	// 3. Kết nối hạ tầng RabbitMQ & Redis (hoạt động chế độ fallback nếu lỗi)
	eventPublisher := messaging.NewRabbitPublisher(config.AppConfig)
	defer eventPublisher.Close()
	config.InitRedis()

	// 4. Khởi tạo các tầng nghiệp vụ
	// Repositories
	walletRepo := repository.NewWalletRepository(config.DB)
	paymentRepo := repository.NewPaymentRepository(config.DB)
	withdrawalRepo := repository.NewWithdrawalRepository(config.DB)
	outboxRepo := repository.NewOutboxRepository(config.DB)

	// Usecases
	walletUsecase := appwallet.NewUsecase(walletRepo)

	// Cổng thanh toán chọn theo env: VNPay (mặc định) hoặc SePay (xem payment_gateway.go).
	gatewaySetup, err := selectPaymentGateway(os.Getenv)
	if err != nil {
		log.Fatalf("Invalid payment gateway config: %v", err)
	}
	log.Printf("💳 Payment gateway: %s", gatewaySetup.Name)

	systemWalletUserID, err := uuid.Parse(config.AppConfig.SystemWalletUserID)
	if err != nil {
		log.Fatalf("Invalid SYSTEM_WALLET_USER_ID: %v", err)
	}

	paymentUoW := repository.NewUnitOfWork(config.DB, walletUsecase)
	paymentUsecase := apppayment.NewUsecaseWithOptions(paymentRepo, paymentUoW, gatewaySetup.Gateway, bookingSvcClient, apppayment.Options{
		OrderTTL:       config.AppConfig.PaymentOrderTTL,
		MinimumWindow:  config.AppConfig.PaymentMinUsableWindow,
		ManagedExperts: profileClient,
		Profiles:       profileClient,
		Appointments:   bookingSvcClient,

		SystemWalletUserID: systemWalletUserID,
	})
	withdrawalUsecase := appwithdrawal.NewUsecase(withdrawalRepo, walletUsecase)

	// Handlers
	wHandler := walletHandler.NewHandler(walletUsecase).WithManagedReader(appwallet.NewManagedReader(walletRepo, profileClient))
	pHandler := paymentHandler.NewHandler(paymentUsecase)
	if gatewaySetup.SePayIPN != nil {
		pHandler.WithSePayIPN(*gatewaySetup.SePayIPN)
	}
	wdHandler := withdrawalHandler.NewHandler(withdrawalUsecase)

	// 4.1 gRPC server: booking-service tra số tiền thanh toán của lịch hẹn (PaymentQueryService)
	appointmentPayments, ok := paymentRepo.(paymentgrpc.AppointmentPaymentReader)
	if !ok {
		log.Fatal("payment repository does not implement the payment gRPC contract")
	}
	grpcServer, err := paymentgrpc.Start(":"+config.AppConfig.GRPCPort,
		paymentgrpc.NewPaymentQueryServer(appointmentPayments), middleware.VerifyInternalBearer)
	if err != nil {
		log.Fatalf("Failed to start payment gRPC server: %v", err)
	}
	defer grpcServer.GracefulStop()

	// 5. Khởi chạy Tần số quét (Background Workers)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Tiền thanh toán lịch hẹn nằm ở ví hệ thống và chỉ được chi trả cho chuyên gia khi
	// booking-service báo buổi tư vấn hoàn tất (POST /internal/payments/appointments/:id/settle),
	// nên không còn worker giải phóng tiền hold theo thời gian.

	// Worker 2: Xử lý timeout của các yêu cầu rút PROCESSING quá 5 phút
	withdrawalWorker := appwithdrawal.NewWorker(config.DB, withdrawalUsecase, 5*time.Minute)
	go withdrawalWorker.Start(ctx)

	// Worker 3: Quét Outbox events để dispatch (gRPC sang Booking + event payment.* lên RabbitMQ)
	outboxPublisher := messaging.NewPublisherWithOptions(outboxRepo, bookingSvcClient, messaging.PublisherOptions{
		PollInterval: config.AppConfig.OutboxPollInterval,
		MaxAttempts:  config.AppConfig.OutboxMaxAttempts,
		BaseBackoff:  config.AppConfig.OutboxBaseBackoff,
		MaxBackoff:   config.AppConfig.OutboxMaxBackoff,
		BatchSize:    config.AppConfig.OutboxBatchSize,
		Events:       eventPublisher,
	})
	go outboxPublisher.Start(ctx)

	// Worker 4: Đối soát ví (Ledger Audit) & Đối soát giao dịch VNPay
	reconciliationWorker := appwallet.NewReconciliationWorker(config.DB)
	go reconciliationWorker.Start(ctx)

	// 6. Khởi tạo Gin Router
	r := gin.Default()

	// Đăng ký API endpoints
	routes.SetupRoutes(r, wHandler, pHandler, wdHandler)

	// Swagger endpoint
	r.GET("/swagger-ui/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	r.GET("/", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"message": "Payment Service is running smoothly with clean architecture!",
		})
	})

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"service": "payment-service",
			"status":  "up and running",
			"db":      "connected",
		})
	})

	// 7. Chạy Server
	port := config.AppConfig.ServerPort
	log.Printf("🚀 Payment Service đang chạy tại http://localhost:%s", port)
	if err := r.Run(":" + port); err != nil {
		log.Fatalf("Không thể khởi chạy Server: %v", err)
	}
}
