// Package logger is the single logging entry point of the server.
package logger

import (
	"log/slog"
	"os"
	"strings"
)

var base = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

// Init configures the global logger level.
func Init(level string) {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	base = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
	slog.SetDefault(base)
}

// Info logs an informational message.
func Info(msg string, args ...any) { base.Info(msg, args...) }

// Debug logs a debug message.
func Debug(msg string, args ...any) { base.Debug(msg, args...) }

// Warn logs a warning.
func Warn(msg string, args ...any) { base.Warn(msg, args...) }

// Error logs an error.
func Error(msg string, args ...any) { base.Error(msg, args...) }
