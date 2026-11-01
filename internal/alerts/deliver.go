package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// ErrUnsafeDestination refuses a webhook host that resolves anywhere outside
// the global unicast space, including a mixed answer.
var ErrUnsafeDestination = errors.New("alerts: unsafe destination")

// ErrWebhookRejected reports a non-2xx answer. The response is never read.
var ErrWebhookRejected = errors.New("alerts: webhook rejected")

// Sender delivers one signed payload. Tests replace it to observe attempts
// without opening a socket.
type Sender interface {
	Send(ctx context.Context, target string, body []byte, headers map[string]string) error
}

// HTTPSender posts to a public HTTPS endpoint with a five second timeout and
// no redirect following. It resolves the host itself so the address that was
// validated is the address that is dialled, which closes the rebinding gap
// between the URL guard and the connection.
type HTTPSender struct {
	// Timeout bounds one delivery; zero applies five seconds.
	Timeout time.Duration
}

// Send performs one POST. A 3xx is a rejection because redirects are never
// followed, and the response body is closed unread.
func (s HTTPSender) Send(ctx context.Context, target string, body []byte, headers map[string]string) error {
	parsed, err := url.Parse(target)
	if err != nil {
		return ErrUnsafeDestination
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, ErrUnsafeDestination
			}
			addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(addresses) == 0 {
				return nil, ErrUnsafeDestination
			}
			for _, candidate := range addresses {
				address, ok := netip.AddrFromSlice(candidate.IP)
				if !ok || !IsGlobal(address) {
					return nil, ErrUnsafeDestination
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(addresses[0].IP.String(), port))
		},
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return ErrUnsafeDestination
	}
	if parsed.Path == "" {
		request.URL.Path = "/"
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return ErrWebhookRejected
	}
	return nil
}

// payload is the exact JSON body a receiver sees: five keys, sorted, no
// whitespace, and never any exception or user content.
type payload struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	OccurredAt string `json:"occurred_at"`
	Occurrence int64  `json:"occurrence"`
	Severity   string `json:"severity"`
}

// DeliverDue sends at most ten alerts that are due, one attempt per alert.
// Network I/O happens outside the transaction because the pool holds a single
// connection; the claim token makes a crash recoverable after 60 seconds.
func (s *Service) DeliverDue(ctx context.Context, now time.Time) (map[string]int, error) {
	now = now.UTC()
	delivered := 0
	for attempt := 0; attempt < 10; attempt++ {
		token := store.NewUUID()
		token = strings.ReplaceAll(token, "-", "")
		var chosen *deliveryRow
		var target string
		var secret string
		stop := false
		err := func() error {
			transaction, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			committed := false
			defer func() {
				if !committed {
					_ = transaction.Rollback()
				}
			}()
			finish := func(stopNow bool) error {
				if err := transaction.Commit(); err != nil {
					return err
				}
				committed = true
				stop = stopNow
				return nil
			}
			settings, err := Load(ctx, transaction)
			if err != nil {
				return err
			}
			if !settings.Bool("enabled") || !settings.Bool("webhook_enabled") {
				return finish(true)
			}
			target = settings.String("webhook_url")
			secret = s.Getenv("VIDORA_ALERT_WEBHOOK_SECRET")
			timestamp := pythonISO(now)
			if _, err := transaction.ExecContext(ctx,
				"UPDATE admin_alerts SET webhook_state='failed',claim_token=NULL,claim_until=NULL,"+
					"delivery_error='Webhook delivery attempts exhausted.' "+
					"WHERE webhook_state='sending' AND attempts>=5 AND julianday(claim_until)<=julianday(?)",
				timestamp); err != nil {
				return err
			}
			var row deliveryRow
			var occurrences, attempts int64
			var lastNotified string
			var severity, kind, id string
			err = transaction.QueryRowContext(ctx,
				"SELECT id,kind,severity,last_notified_at,occurrences,attempts FROM admin_alerts "+
					"WHERE active=1 AND webhook_state IN ('pending','sending') AND attempts<5 "+
					"AND julianday(next_attempt_at)<=julianday(?) "+
					"AND (claim_until IS NULL OR julianday(claim_until)<=julianday(?)) "+
					"ORDER BY next_attempt_at,id LIMIT 1", timestamp, timestamp).
				Scan(&id, &kind, &severity, &lastNotified, &occurrences, &attempts)
			if errors.Is(err, sql.ErrNoRows) {
				return finish(true)
			}
			if err != nil {
				return err
			}
			row = deliveryRow{id: id, kind: kind, severity: severity,
				lastNotified: lastNotified, occurrences: occurrences, attempts: attempts}
			if _, err := transaction.ExecContext(ctx,
				"UPDATE admin_alerts SET webhook_state='sending',attempts=attempts+1,claim_token=?,claim_until=? WHERE id=?",
				token, pythonISO(now.Add(60*time.Second)), row.id); err != nil {
				return err
			}
			chosen = &row
			return finish(false)
		}()
		if err != nil {
			return nil, err
		}
		if stop {
			break
		}
		body, err := json.Marshal(payload{ID: chosen.id, Kind: chosen.kind, Severity: chosen.severity,
			OccurredAt: chosen.lastNotified, Occurrence: chosen.occurrences})
		if err != nil {
			return nil, err
		}
		stamp := fmt.Sprintf("%d", now.Unix())
		headers := map[string]string{
			"Content-Type":       "application/json",
			"X-Vidora-Timestamp": stamp,
			"Idempotency-Key":    fmt.Sprintf("%s:%d", chosen.id, chosen.occurrences),
		}
		if secret != "" {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(stamp))
			mac.Write([]byte("."))
			mac.Write(body)
			headers["X-Vidora-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}
		sender := s.Sender
		if sender == nil {
			sender = HTTPSender{}
		}
		success := sender.Send(ctx, target, body, headers) == nil
		if !success {
			s.logf("Operational alert webhook delivery failed")
		}
		counts := chosen.attempts + 1
		state := "pending"
		deliveredAt := any(nil)
		if success {
			state = "delivered"
			deliveredAt = pythonISO(now)
			delivered++
		} else if counts >= 5 {
			state = "failed"
		}
		backoff := backoffSeconds(counts)
		detail := any(nil)
		if !success {
			detail = "Webhook delivery failed; destination and response omitted."
		}
		if _, err := s.DB.ExecContext(ctx,
			"UPDATE admin_alerts SET webhook_state=?,attempts=?,next_attempt_at=?,claim_token=NULL,claim_until=NULL,"+
				"delivery_error=?,delivered_at=? WHERE id=? AND claim_token=?",
			state, counts, pythonISO(now.Add(time.Duration(backoff)*time.Second)),
			detail, deliveredAt, chosen.id, token); err != nil {
			return nil, err
		}
	}
	return map[string]int{"delivered": delivered}, nil
}

// backoffSeconds doubles the wait per attempt, capped at one hour.
func backoffSeconds(attempts int64) int64 {
	delay := int64(60)
	for index := int64(1); index < attempts; index++ {
		delay *= 2
		if delay >= 3600 {
			return 3600
		}
	}
	return delay
}

type deliveryRow struct {
	id           string
	kind         string
	severity     string
	lastNotified string
	occurrences  int64
	attempts     int64
}

// Tick evaluates and delivers in one pass.
func (s *Service) Tick(ctx context.Context) (map[string]int, error) {
	now := s.Now().UTC()
	result, err := s.Evaluate(ctx, now)
	if err != nil {
		return nil, err
	}
	delivery, err := s.DeliverDue(ctx, now)
	if err != nil {
		return nil, err
	}
	for key, value := range delivery {
		result[key] = value
	}
	return result, nil
}
