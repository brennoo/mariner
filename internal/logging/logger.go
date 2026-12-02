package logging

import (
	"io"
	"os"
	"time"

	"github.com/rs/zerolog"
)

// Logger provides structured logging.
type Logger struct {
	logger zerolog.Logger
}

// LogFormat represents the logging output format.
type LogFormat string

const (
	LogFormatJSON    LogFormat = "json"
	LogFormatConsole LogFormat = "console"
)

// NewLogger creates a new logger instance with an isolated log level.
func NewLogger(level string, format LogFormat) *Logger {
	logLevel, err := zerolog.ParseLevel(level)
	if err != nil || level == "" {
		logLevel = zerolog.InfoLevel
	}

	var output io.Writer = os.Stdout
	if format == LogFormatConsole {
		output = zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.RFC3339}
	}

	return &Logger{
		logger: zerolog.New(output).Level(logLevel).With().Timestamp().Logger(),
	}
}

// WithFields creates a child logger with additional structured fields.
func (l *Logger) WithFields(fields map[string]any) *Logger {
	if l == nil {
		return NewLogger("info", LogFormatJSON)
	}
	ctx := l.logger.With()
	for k, v := range fields {
		ctx = ctx.Interface(k, v)
	}
	return &Logger{
		logger: ctx.Logger(),
	}
}

func (l *Logger) Info(msg string) {
	l.logger.Info().Msg(msg)
}

func (l *Logger) Infof(msg string, fields map[string]any) {
	appendFields(l.logger.Info(), fields).Msg(msg)
}

func (l *Logger) Debug(msg string) {
	l.logger.Debug().Msg(msg)
}

func (l *Logger) Debugf(msg string, fields map[string]any) {
	appendFields(l.logger.Debug(), fields).Msg(msg)
}

func (l *Logger) Warn(msg string) {
	l.logger.Warn().Msg(msg)
}

func (l *Logger) Warnf(msg string, fields map[string]any) {
	appendFields(l.logger.Warn(), fields).Msg(msg)
}

func (l *Logger) Error(msg string) {
	l.logger.Error().Msg(msg)
}

func (l *Logger) Errorf(msg string, err error) {
	l.logger.Error().Err(err).Msg(msg)
}

func (l *Logger) ErrorfWithFields(msg string, err error, fields map[string]any) {
	appendFields(l.logger.Error().Err(err), fields).Msg(msg)
}

func (l *Logger) Fatal(msg string) {
	l.logger.Fatal().Msg(msg)
}

func (l *Logger) Fatalf(msg string, err error) {
	l.logger.Fatal().Err(err).Msg(msg)
}

func appendFields(event *zerolog.Event, fields map[string]any) *zerolog.Event {
	for k, v := range fields {
		event = event.Interface(k, v)
	}
	return event
}
