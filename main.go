package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ZebraOps/zebra-gateway/config"
	"github.com/ZebraOps/zebra-gateway/internal/api"
	"github.com/ZebraOps/zebra-gateway/internal/audit"
	"github.com/ZebraOps/zebra-gateway/internal/handler"
	"github.com/ZebraOps/zebra-gateway/internal/middleware"
	"github.com/ZebraOps/zebra-gateway/internal/model"
	"github.com/ZebraOps/zebra-gateway/internal/rbac"
	"github.com/ZebraOps/zebra-gateway/internal/router"
	"github.com/ZebraOps/zebra-gateway/internal/store"
	"github.com/ZebraOps/zebra-gateway/pkg/cache"
	"github.com/ZebraOps/zebra-gateway/pkg/log"
	nacosClient "github.com/ZebraOps/zebra-gateway/pkg/nacos"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.uber.org/zap"
	"gorm.io/gorm"

	_ "github.com/ZebraOps/zebra-gateway/docs" // swagger 文档初始化
)

// @title           ZebraGateway API
// @version         1.0.0
// @description     基于 Gin 的轻量级 API 网关，对接 ZebraRBAC 实现网关层权限校验。\n\n## 鉴权说明\n\n除白名单接口外，所有接口需在请求头中携带 JWT Token：\n```\nAuthorization: Bearer <token>\n```\n\nToken 通过 `POST /rbac/login/access-token` 获取。
// @host            localhost:4121
// @BasePath        /
// @securityDefinitions.apikey  BearerAuth
// @in                          header
// @name                        Authorization
// @description                 格式：Bearer <JWT Token>
func main() {
	defer log.Sync()

	// --- 加载配置 ---
	cfg := config.Load()

	// --- 初始化日志 ---
	if err := log.InitWithConfig(cfg.Logging); err != nil {
		fmt.Fprintln(os.Stderr, "初始化日志失败:", err)
		os.Exit(1)
	}
	logger := log.L()
	
	logger.Info("========================================")
	logger.Info("ZebraGateway 正在启动...")
	logger.Info("========================================")

	// --- 初始化 Nacos 客户端（可选） ---
	var nacos *nacosClient.Client
	var nacosLoader *nacosClient.ConfigLoader
	
	if cfg.NacosServerAddr != "" {
		logger.Info("检测到 Nacos 配置，开始初始化 Nacos 客户端",
			zap.String("server", cfg.NacosServerAddr),
			zap.String("namespace", cfg.NacosNamespace),
		)
		
		nc, err := nacosClient.NewClient(nacosClient.Config{
			ServerAddr: cfg.NacosServerAddr,
			Namespace:  cfg.NacosNamespace,
			Username:   cfg.NacosUsername,
			Password:   cfg.NacosPassword,
			Group:      cfg.NacosGroup,
			LogLevel:   cfg.Logging.Level,
		}, logger)
		
		if err != nil {
			logger.Error("Nacos 客户端初始化失败，将使用本地配置", zap.Error(err))
		} else {
			nacos = nc
			nacosLoader = nacosClient.NewConfigLoader(nc, logger)
			
			// 从 Nacos 加载配置（覆盖本地配置）
			logger.Info("正在从 Nacos 加载配置...")
			
			// 加载数据库配置
			if dbURL := nacosLoader.LoadDatabaseURL(cfg.DatabaseURL); dbURL != "" {
				cfg.DatabaseURL = dbURL
			}
			
			// 加载 JWT 密钥
			if jwtSecret := nacosLoader.LoadJWTSecret(cfg.JWTSecret); jwtSecret != "" {
				cfg.JWTSecret = jwtSecret
			}
			
			// 加载缓存 TTL
			cfg.CacheTTL = nacosLoader.LoadCacheTTL(cfg.CacheTTL)
			
			// 加载路由重载间隔
			cfg.RouteReloadInterval = nacosLoader.LoadRouteReloadInterval(cfg.RouteReloadInterval)
			
			// 如果启用服务发现，从 Nacos 获取 RBAC 服务地址
			if cfg.UseServiceDiscovery {
				logger.Info("已启用服务发现，尝试从 Nacos 发现 ZebraRBAC 服务...")
				rbacURL, err := nacosLoader.DiscoverRBACService()
				if err != nil {
					logger.Warn("服务发现失败，使用配置中的 RBAC 地址", zap.Error(err))
				} else {
					cfg.RbacURL = rbacURL
					logger.Info("✓ 服务发现成功", zap.String("rbacURL", rbacURL))
				}
			}
			
			logger.Info("✓ Nacos 配置加载完成")
		}
	} else {
		logger.Info("未配置 Nacos，使用本地配置")
	}
	
	logger.Info("当前配置",
		zap.String("port", cfg.Port),
		zap.String("rbacURL", cfg.RbacURL),
		zap.Int("cacheTTL", cfg.CacheTTL),
		zap.Duration("routeReloadInterval", cfg.RouteReloadInterval),
	)

	// --- 连接数据库，初始化动态路由管理器 ---
	if cfg.DatabaseURL == "" {
		logger.Fatal("DatabaseURL 未配置，请在 config/configs.yaml 中设置 app.DatabaseURL")
	}
	db, err := store.New(cfg.DatabaseURL)
	if err != nil {
		logger.Fatal("连接数据库失败", zap.Error(err))
	}

	// 若数据库为空，自动将 YAML 配置中的静态路由和白名单导入数据库
	seedFromConfig(db, cfg, logger)

	// 访问日志：异步写库，请求路径上只做一次 channel 发送。
	// 队列长度与批量大小走环境变量，默认 4096 / 200。
	accessLog := audit.New(db, logger, envInt("ZEBRA_ACCESS_LOG_BUFFER", 4096),
		envInt("ZEBRA_ACCESS_LOG_BATCH", 200), time.Second)
	defer accessLog.Close(5 * time.Second)
	// 分级保留：读请求短、写请求长（写操作才是审计要找的东西）
	// 写操作的保留期短于读请求时会被 normalize 抬到相同值，避免「配置变更先消失」
	keepPolicy := audit.KeepPolicy{
		ReadDays:  envInt("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30),
		WriteDays: envInt("ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE", 180),
	}
	audit.StartRetention(context.Background(), db, logger, keepPolicy)

	routeManager, err := router.New(db, logger)
	if err != nil {
		logger.Fatal("初始化路由管理器失败", zap.Error(err))
	}
	routeManager.StartAutoReload(cfg.RouteReloadInterval)

	// --- 初始化 RBAC 客户端和权限缓存 ---
	rbacClient := rbac.New(cfg.RbacURL)
	authCache := cache.New(cfg.CacheTTL)
	
	// 如果启用了服务发现，启动定时任务刷新 RBAC 服务地址
	if nacos != nil && cfg.UseServiceDiscovery {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			
			for range ticker.C {
				rbacURL, err := nacosLoader.DiscoverRBACService()
				if err != nil {
					logger.Warn("定时服务发现失败", zap.Error(err))
					continue
				}
				
				// 如果地址变更，更新 RBAC 客户端
				if rbacURL != rbacClient.GetBaseURL() {
					logger.Info("RBAC 服务地址已变更",
						zap.String("old", rbacClient.GetBaseURL()),
						zap.String("new", rbacURL),
					)
					rbacClient.UpdateBaseURL(rbacURL)
				}
			}
		}()
		logger.Info("✓ 已启动 RBAC 服务发现定时任务（30s 刷新）")
	}

	// --- 构建静态白名单（YAML 来源） ---
	var whitelist []middleware.WhitelistEntry
	for _, w := range cfg.Whitelist {
		whitelist = append(whitelist, middleware.WhitelistEntry{
			Method: w.Method,
			Path:   w.Path,
		})
	}

	// 内部接口：RBAC 改完权限后主动清缓存，走白名单（不带用户 JWT），
	// 由 X-Internal-Token 校验——不放进白名单的话它自己就会被权限拦住，永远调不通。
	whitelist = append(whitelist, middleware.WhitelistEntry{
		Method: "POST",
		Path:   "/__internal/purge-auth-cache",
	})

	// --- 初始化 Gin ---
	r := gin.New()
	r.Use(gin.Recovery())
	// CORS：内置默认（本地开发）+ 配置里的 app.AllowOrigins（内网穿透 / 正式域名）
	// 浏览器对「非 GET」请求一律带 Origin（同源也带），不在白名单里 gin-cors 会直接 403。
	// 之前只写了 4120（vite dev），走边缘 18080 的写操作（保存模板、调 HPA、扩容…）全部 403，
	// 但 GET 不带 Origin 所以看不出来——这类问题特别容易误判成「后端接口坏了」。
	allowOrigins := []string{
		"http://127.0.0.1:4120",
		"http://localhost:4120",
		"http://192.168.3.15:4120",
		"http://127.0.0.1:18080",
		"http://localhost:18080",
		"http://192.168.3.15:18080",
		"https://zebra.zops.org.cn",
	}
	allowOrigins = append(allowOrigins, cfg.AllowOrigins...)
	r.Use(cors.New(cors.Config{
		AllowOrigins: allowOrigins,
		AllowMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders: []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Requested-With"},
		ExposeHeaders: []string{"Content-Length", "Content-Type"},
		AllowCredentials: false,
		MaxAge: 12 * time.Hour,
	}))
	r.Use(middleware.Metrics())
	r.Use(middleware.RequestLogger(logger, accessLog, routeManager.AllRoutes))
	r.Use(middleware.Auth(cfg.JWTSecret, rbacClient, authCache, whitelist, logger, routeManager, routeManager))

	// --- Swagger UI（静态白名单内，无需鉴权） ---
	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// --- 网关自身接口 ---
	r.GET("/health", api.Health)

	// Prometheus 指标（只绑 127.0.0.1，监控栈内部抓取）
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// 内部接口：清权限缓存（RBAC 在权限/角色/项目授权变更后调用）
	r.POST("/__internal/purge-auth-cache", func(c *gin.Context) {
		expect := os.Getenv("ZEBRA_INTERNAL_TOKEN")
		if expect == "" || c.GetHeader("X-Internal-Token") != expect {
			c.JSON(401, gin.H{"code": 401, "message": "internal token 无效"})
			return
		}
		authCache.FlushAll()
		logger.Info("权限缓存已按 RBAC 请求清空")
		c.JSON(200, gin.H{"code": 0, "message": "ok"})
	})

	// --- 管理接口（路由和白名单 CRUD） ---
	rh := handler.NewRouteHandler(routeManager)
	admin := r.Group("/admin")
	{
		routes := admin.Group("/routes")
		routes.GET("", rh.ListRoutes)
		routes.POST("", rh.CreateRoute)
		routes.POST("/reload", rh.ReloadRoutes)
		routes.PUT("/:id", rh.UpdateRoute)
		routes.DELETE("/:id", rh.DeleteRoute)
		routes.POST("/:id/enable", rh.EnableRoute)
		routes.POST("/:id/disable", rh.DisableRoute)

		// 访问日志查询（平台审计）。注册在 /admin 组下，
		// 权限走 RBAC 功能点（uri = /admin/logs*），和路由管理同一套校验。
		lh := handler.NewLogHandler(db)
		logs := admin.Group("/logs")
		logs.GET("", lh.List)
		logs.GET("/summary", lh.Summary)
		logs.GET("/retention", lh.Retention)
		// CSV 导出：取证用，与列表同一套筛选条件
		logs.GET("/export", lh.Export)

		wl := admin.Group("/whitelists")
		wl.GET("", rh.ListWhitelists)
		wl.POST("", rh.CreateWhitelist)
		wl.DELETE("/:id", rh.DeleteWhitelist)
	}

	// --- 动态反向代理（NoRoute 捕获所有未匹配路径） ---
	r.NoRoute(routeManager.ServeProxy)

	// --- 注册服务到 Nacos ---
	if nacos != nil {
		serviceIP := getLocalIP()
		servicePort := getPortNumber(cfg.Port)
		
		err := nacos.RegisterInstance("zebra-gateway", serviceIP, uint64(servicePort), map[string]string{
			"version":   "1.0.0",
			"endpoints": "/admin,/swagger,/health",
			"description": "ZebraGateway API 网关服务",
		})
		
		if err != nil {
			logger.Error("服务注册失败", zap.Error(err))
		} else {
			logger.Info("✓ 服务注册成功",
				zap.String("service", "zebra-gateway"),
				zap.String("ip", serviceIP),
				zap.Uint64("port", uint64(servicePort)),
			)
		}
	}

	addr := fmt.Sprintf(":%s", cfg.Port)
	logger.Info("========================================")
	logger.Info("ZebraGateway 启动成功", zap.String("addr", addr))
	logger.Info("========================================")

	// --- 启动服务器，支持优雅关闭 ---
	srv := make(chan error, 1)
	go func() {
		srv <- r.Run(addr)
	}()

	// 等待中断信号
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-srv:
		logger.Fatal("服务器启动失败", zap.Error(err))
	case sig := <-quit:
		logger.Info("收到退出信号，开始优雅关闭...", zap.String("signal", sig.String()))
		
		// 注销 Nacos 服务
		if nacos != nil {
			serviceIP := getLocalIP()
			servicePort := getPortNumber(cfg.Port)
			
			err := nacos.DeregisterInstance("zebra-gateway", serviceIP, uint64(servicePort))
			if err != nil {
				logger.Error("服务注销失败", zap.Error(err))
			} else {
				logger.Info("✓ 服务注销成功")
			}
		}
		
		logger.Info("ZebraGateway 已关闭")
	}
}

// getLocalIP 获取本机 IP 地址
func getLocalIP() string {
	// 优先使用环境变量
	if ip := os.Getenv("SERVICE_IP"); ip != "" {
		return ip
	}
	
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	
	localAddr := conn.LocalAddr().(*net.UDPAddr)
	return localAddr.IP.String()
}

// getPortNumber 从端口字符串提取端口号
func getPortNumber(port string) int {
	var p int
	fmt.Sscanf(port, "%d", &p)
	if p == 0 {
		return 4121
	}
	return p
}

// seedFromConfig 在数据库中没有任何路由时，将 YAML 配置中的服务路由和白名单导入数据库。
// 这样首次启动时无需手动通过 CLI 配置路由。
func seedFromConfig(db *gorm.DB, cfg *config.Config, logger *zap.Logger) {
	var routeCount int64
	// 这里的错误必须处理：Count 失败会把 routeCount 当 0，于是每次启动都重复导入一份路由；
	// Create 失败则「看起来导入了，其实库里没有」，排查时只能靠猜。
	if err := db.Model(&model.ServiceRoute{}).Count(&routeCount).Error; err != nil {
		logger.Error("统计已有服务路由失败，跳过 YAML 导入", zap.Error(err))
	} else if routeCount == 0 && len(cfg.Services) > 0 {
		for _, svc := range cfg.Services {
			route := model.ServiceRoute{
				Prefix:      svc.Prefix,
				Target:      svc.Target,
				Rewrite:     svc.Rewrite,
				Description: "从 YAML 配置自动导入",
				Enabled:     true,
			}
			if err := db.Create(&route).Error; err != nil {
				logger.Error("导入服务路由失败", zap.String("prefix", route.Prefix), zap.Error(err))
			}
		}
		logger.Info("已将 YAML 服务路由导入数据库", zap.Int("count", len(cfg.Services)))
	}

	var wlCount int64
	if err := db.Model(&model.WhitelistRoute{}).Count(&wlCount).Error; err != nil {
		logger.Error("统计已有白名单失败，跳过 YAML 导入", zap.Error(err))
	}
	if wlCount == 0 && len(cfg.Whitelist) > 0 {
		for _, w := range cfg.Whitelist {
			item := model.WhitelistRoute{
				Method:      w.Method,
				Path:        w.Path,
				Description: "从 YAML 配置自动导入",
			}
			if err := db.Create(&item).Error; err != nil {
			logger.Error("导入白名单失败", zap.String("path", item.Path), zap.Error(err))
		}
		}
		logger.Info("已将 YAML 白名单导入数据库", zap.Int("count", len(cfg.Whitelist)))
	}
}

// envInt 读整型环境变量，缺省或非法时用默认值。
// 放在 main 里而不是各 handler 里：只有启动参数才需要它。
func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
