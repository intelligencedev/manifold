package obs

import (
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// JSONLogger is a minimal structured logger that routes through the shared
// zerolog pipeline (file/console sinks, side channels, and the OTLP log
// bridge) instead of writing to stdout directly, so records keep the same
// redaction and trace-correlation behavior as the rest of the process.
type JSONLogger struct{}

func (l *JSONLogger) log(level, msg string, fields map[string]any) {
	var event *zerolog.Event
	switch level {
	case "error":
		event = log.Error()
	case "debug":
		event = log.Debug()
	default:
		event = log.Info()
	}
	for key, value := range fields {
		event = event.Interface(key, value)
	}
	event.Msg(msg)
}

func (l *JSONLogger) Info(msg string, fields map[string]any)  { l.log("info", msg, fields) }
func (l *JSONLogger) Error(msg string, fields map[string]any) { l.log("error", msg, fields) }
func (l *JSONLogger) Debug(msg string, fields map[string]any) { l.log("debug", msg, fields) }
