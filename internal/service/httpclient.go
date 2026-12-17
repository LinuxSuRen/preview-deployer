package service

import (
	"bytes"
	"net/http"
	"time"
)

var webhookClient = &http.Client{Timeout: 15 * time.Second, Transport: outboundTransport}

func httpNewRequest(url string, body []byte) (*http.Request, error) {
	return http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
}
