package tools

import (
	"net/http"
	"time"

	"github.com/LEX0RE/rockpload/app/tools/logger"
)

const defaultResponseHeaderTimeout = 30 * time.Second

func ConfigureHTTPDefaults() {
	logger.FuncDebug()

	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		transport.ResponseHeaderTimeout = defaultResponseHeaderTimeout
	}
}
