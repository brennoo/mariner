package webhook

import (
	"net/http"
	"sync"

	"github.com/google/go-github/v59/github"
)

const maxWebhookBodyBytes = 10 << 20 // 10 MiB

type WebhookServer struct {
	dispatcher    *EventDispatcher
	webhookSecret string
	wg            sync.WaitGroup
}

func NewWebhookServer(dispatcher *EventDispatcher, webhookSecret string) *WebhookServer {
	return &WebhookServer{
		dispatcher:    dispatcher,
		webhookSecret: webhookSecret,
	}
}

func (s *WebhookServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && (r.URL.Path == "/healthz" || r.URL.Path == "/readyz") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.webhookSecret == "" {
		http.Error(w, "webhook secret not configured", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)

	body, err := github.ValidatePayload(r, []byte(s.webhookSecret))
	if err != nil {
		http.Error(w, "invalid webhook signature", http.StatusUnauthorized)
		return
	}

	eventType := r.Header.Get("X-GitHub-Event")
	if eventType == "" {
		http.Error(w, "missing X-GitHub-Event header", http.StatusBadRequest)
		return
	}

	s.wg.Add(1)
	go func() { //nolint:contextcheck // webhook processing runs asynchronously after HTTP response returns
		defer s.wg.Done()
		s.dispatcher.Dispatch(eventType, body)
	}()

	w.WriteHeader(http.StatusAccepted)
}

// Wait blocks until all in-flight webhook events have finished processing.
func (s *WebhookServer) Wait() {
	s.wg.Wait()
}
