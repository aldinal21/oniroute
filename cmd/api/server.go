package main

import (
	"context"
	"net/http"
	"oniroute/internal/config"
	"oniroute/internal/domain"
	"oniroute/internal/handlers"
	"oniroute/pkg/logger"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	echoSwagger "github.com/swaggo/echo-swagger"
)

type Server struct {
	echo    *echo.Echo
	config  *config.Config
	service domain.ModelService
}

func NewServer(cfg *config.Config, svc domain.ModelService, handler *handlers.ProxyHandler) *Server {
	e := echo.New()
	e.HideBanner = true

	e.Use(middleware.RequestLoggerWithConfig(middleware.RequestLoggerConfig{
		LogStatus: true, LogURI: true, LogMethod: true,
		LogValuesFunc: func(c echo.Context, v middleware.RequestLoggerValues) error {
			logger.Log.Info("request", "method", v.Method, "uri", v.URI, "status", v.Status)
			return nil
		},
	}))
	e.Use(middleware.Recover())
	e.Use(middleware.CORS())

	// API Routes
	e.GET("/ping", handler.HealthCheck)
	e.POST("/v1/chat/completions", handler.OniProxyHandler)
	e.POST("/v1/embeddings", handler.OniEmbeddingsHandler)
	e.GET("/v1/models", handler.OpenAIModels)
	e.GET("/v1/models/oni", handler.GetModels)
	e.GET("/v1/models/fallbacks", handler.GetFallbacks)
	e.GET("/swagger/*", echoSwagger.WrapHandler)

	return &Server{
		echo:    e,
		config:  cfg,
		service: svc,
	}
}

func (s *Server) Start() error {
	logger.Log.Info("👹 OniRoute started", "port", s.config.Port)
	if err := s.echo.Start(":" + s.config.Port); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	logger.Log.Info("Shutting down server gracefully...")
	return s.echo.Shutdown(ctx)
}
