package upload

import (
	"net/http"
	"time"
)

const (
	apiRequestTimeout     = 30 * time.Second
	replayTransferTimeout = 3 * time.Minute
)

var (
	apiClient      = &http.Client{Timeout: apiRequestTimeout}
	transferClient = &http.Client{Timeout: replayTransferTimeout}
)
