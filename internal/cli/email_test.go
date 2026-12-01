package cli

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const domainID = "0193f0e2-5555-7000-8000-000000000001"

func emailDomain(status string, states ...string) map[string]interface{} {
	purposes := []string{"dkim", "dkim", "return_path"}
	names := []string{"mw1._domainkey", "mw2._domainkey", "bnc"}
	var records []map[string]interface{}
	for i, p := range purposes {
		state := "missing"
		if i < len(states) {
			state = states[i]
		}
		records = append(records, map[string]interface{}{
			"key": p, "purpose": p, "type": "CNAME", "name": names[i] + ".loja.com.br", "value": "x." + names[i] + ".envio.test",
			"required": true, "state": state, "seen": []string{}, "diagnostics": []interface{}{},
			"presented": map[string]string{"name": names[i], "fqdn": names[i] + ".loja.com.br", "value": "x." + names[i] + ".envio.test"},
		})
	}
	return map[string]interface{}{
		"id": domainID, "domain": "loja.com.br", "display_domain": "loja.com.br", "status": status, "verdict": "PARTIAL",
		"records": records, "zone_diagnostics": []interface{}{}, "dns_provider": map[string]interface{}{"id": "cloudflare", "label": "Cloudflare", "automation": "cloudflare_token", "proxy_switch": true}, "next_check_at": "2026-11-29T12:00:00Z",
		"created_at": "2026-11-29T11:00:00Z", "tracking_host_state": "off",
	}
}

func TestEmailDomainsAddPrintsTheRecordsAsTheProviderWantsThem(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("POST /v1/email/domains", 201, emailDomain("PENDING"))
	out, _, err := run(t, srv, t.TempDir(), "email", "domains", "add", "loja.com.br")
	if err != nil {
		t.Fatal(err)
	}
	if jsonOf(t, f.last("POST /v1/email/domains").Body)["domain"] != "loja.com.br" {
		t.Fatal("sent the wrong domain")
	}
	// Relative names, as the provider's panel expects them, and the next step.
	for _, want := range []string{"CNAME", "mw1._domainkey", "x.bnc.envio.test", "to publish", "at Cloudflare", "proxy switched off", "mw email domains check loja.com.br --wait"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "mw1._domainkey.loja.com.br ") {
		t.Fatalf("printed the full name where the panel wants the relative one:\n%s", out)
	}
	// The bare group lists; `list` is the same.
	f.answer("GET /v1/email/domains", 200, []interface{}{emailDomain("PENDING", "found")})
	for _, args := range [][]string{{"email", "domains"}, {"email", "domains", "list"}} {
		out, _, err := run(t, srv, t.TempDir(), args...)
		if err != nil || !strings.Contains(out, "waiting for DNS") || !strings.Contains(out, "1/3") {
			t.Fatalf("%v: %v %q", args, err, out)
		}
	}
}

func TestEmailDomainsCheckWaitsUntilVerified(t *testing.T) {
	f, srv := newFakeAPI(t)
	emailCheckEvery = 10 * time.Millisecond
	f.answer("GET /v1/email/domains", 200, []interface{}{emailDomain("PENDING")})
	var looks int32
	f.on("POST /v1/email/domains/"+domainID+"/check", func(w http.ResponseWriter, _ call) {
		if atomic.AddInt32(&looks, 1) < 3 {
			reply(w, 200, emailDomain("PENDING", "found"))
			return
		}
		reply(w, 200, emailDomain("VERIFIED", "found", "found", "found"))
	})
	out, errOut, err := run(t, srv, t.TempDir(), "email", "domains", "check", "LOJA.com.br.", "--wait")
	if err != nil || !strings.Contains(out, "verified") || atomic.LoadInt32(&looks) != 3 {
		t.Fatalf("%v (%d looks) %q", err, looks, out)
	}
	if !strings.Contains(errOut, "return path (bounces) to publish") {
		t.Fatalf("did not say what it was waiting for: %q", errOut)
	}
}

func TestEmailDomainsRemoveEchoesTheDomain(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/domains", 200, []interface{}{emailDomain("VERIFIED")})
	f.on("DELETE /v1/email/domains/"+domainID, func(w http.ResponseWriter, _ call) { w.WriteHeader(204) })
	if _, _, err := run(t, srv, t.TempDir(), "email", "domains", "remove", "loja.com.br"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("removed without asking: %v", err)
	}
	if out, _, err := runWithInput(t, srv, t.TempDir(), "y\n", "email", "domains", "remove", "loja.com.br"); err != nil || !strings.Contains(out, "removed") {
		t.Fatalf("%v %q", err, out)
	}
	if got := f.last("DELETE /v1/email/domains/" + domainID).Query["confirm"]; len(got) != 1 || got[0] != "loja.com.br" {
		t.Fatalf("confirm %v", got)
	}
}

func TestEmailKeysCreateShowsTheKeyOnceWithWhereToConnect(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/domains", 200, []interface{}{emailDomain("VERIFIED")})
	f.answer("POST /v1/email/keys", 201, map[string]interface{}{
		"key":    map[string]interface{}{"id": "k1", "name": "loja", "mode": "live", "access": "sending", "key_prefix": "mws_live_AbCd", "domains": []map[string]string{{"id": domainID, "domain": "loja.com.br"}}, "expired": false},
		"secret": "mws_live_AbCd-the-whole-key",
	})
	f.answer("GET /v1/email/connection", 200, map[string]interface{}{
		"sending_available": true,
		"smtp":              map[string]interface{}{"host": "smtp.envio.test", "ports": []map[string]interface{}{{"port": 587, "security": "starttls"}}, "username": "apikey"},
		"api":               map[string]string{"base_url": "https://api.envio.test"},
	})
	out, _, err := run(t, srv, t.TempDir(), "email", "keys", "create", "loja", "--domain", "loja.com.br", "--expires", "2027-01-31")
	if err != nil {
		t.Fatal(err)
	}
	body := jsonOf(t, f.last("POST /v1/email/keys").Body)
	if body["mode"] != "live" || body["domain_ids"].([]interface{})[0] != domainID || body["expires_at"] == nil {
		t.Fatalf("sent %v", body)
	}
	if strings.Count(out, "mws_live_AbCd-the-whole-key") != 1 || !strings.Contains(out, "smtp.envio.test: 587 (STARTTLS)") || !strings.Contains(out, "POST https://api.envio.test/v1/messages") {
		t.Fatalf("said:\n%s", out)
	}
	if _, _, err := run(t, srv, t.TempDir(), "email", "keys", "create", "ci", "--sandbox", "--domain", "loja.com.br"); err == nil {
		t.Fatal("a sandbox key took a domain")
	}
	// The list never carries the key.
	f.answer("GET /v1/email/keys", 200, []map[string]interface{}{{"id": "k1", "name": "loja", "mode": "live", "key_prefix": "mws_live_AbCd", "domains": []interface{}{}, "expired": false}})
	f.on("DELETE /v1/email/keys/k1", func(w http.ResponseWriter, _ call) { w.WriteHeader(204) })
	if out, _, err := run(t, srv, t.TempDir(), "email", "keys", "revoke", "loja", "--yes"); err != nil || !strings.Contains(out, "revoked") {
		t.Fatalf("revoke: %v %q", err, out)
	}
}

// The platform may pause sending for everybody (its kill switch): said as
// what it is, with what still works — never as a product not launched yet.
func TestEmailStatusSaysWhenThePlatformPausedSending(t *testing.T) {
	status := func(available bool) string {
		f, srv := newFakeAPI(t)
		f.answer("GET /v1/email/health", 200, map[string]interface{}{"status": "active", "tier": "new"})
		f.answer("GET /v1/email/domains", 200, []interface{}{emailDomain("VERIFIED")})
		f.answer("GET /v1/email/connection", 200, map[string]interface{}{"sending_available": available})
		out, _, err := run(t, srv, t.TempDir(), "email")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := status(false); !strings.Contains(out, "Sending is paused on the platform right now") || !strings.Contains(out, "Sandbox keys work") || strings.Contains(out, "not open") {
		t.Fatalf("paused:\n%s", out)
	}
	if out := status(true); strings.Contains(out, "paused on the platform") {
		t.Fatalf("open:\n%s", out)
	}
}

func TestEmailSendGoesToTheSendingAPIWithTheSendingKey(t *testing.T) {
	var got struct {
		auth string
		body map[string]interface{}
	}
	sending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got.auth = r.Header.Get("Authorization")
		_ = json.Unmarshal(raw, &got.body)
		if r.URL.Path != "/v1/messages" {
			w.WriteHeader(404)
			return
		}
		if got.body["template_alias"] == "missing" {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"error":{"code":"template_not_found","message":"No template with that alias."}}`))
			return
		}
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"id":"m-1","message_id":"<m-1@loja.com.br>","status":"queued","suppressed":[{"address":"x@y.com","reason":"hard_bounce"}]}`))
	}))
	t.Cleanup(sending.Close)
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/connection", 200, map[string]interface{}{"sending_available": true, "api": map[string]string{"base_url": sending.URL}})

	if _, _, err := run(t, srv, t.TempDir(), "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--subject", "Oi", "--text", "Olá"); err == nil || !strings.Contains(err.Error(), EmailKeyEnv) {
		t.Fatalf("sent without a key: %v", err)
	}
	t.Setenv(EmailKeyEnv, "mws_live_secret")
	out, _, err := run(t, srv, t.TempDir(), "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--to", "x@y.com", "--subject", "Oi", "--html", "<p>Olá</p>", "--header", "X-Pedido=42")
	if err != nil {
		t.Fatal(err)
	}
	if got.auth != "Bearer mws_live_secret" || got.body["subject"] != "Oi" || got.body["html"] != "<p>Olá</p>" || got.body["headers"].(map[string]interface{})["X-Pedido"] != "42" {
		t.Fatalf("sent %q %v", got.auth, got.body)
	}
	if !strings.Contains(out, "m-1") || !strings.Contains(out, "Not sent to") || !strings.Contains(out, "hard bounce") {
		t.Fatalf("said %q", out)
	}
	// A template by alias; the sending API's own refusal, in its words.
	_, _, err = run(t, srv, t.TempDir(), "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--template", "missing", "--data", `{"pedido":42}`)
	if err == nil || !strings.Contains(err.Error(), "template_not_found") || got.body["template_data"].(map[string]interface{})["pedido"] != float64(42) {
		t.Fatalf("%v %v", err, got.body)
	}
	if _, _, err := run(t, srv, t.TempDir(), "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--template", "x", "--subject", "no"); err == nil {
		t.Fatal("a template took a subject")
	}
}

func TestEmailSendAttachesSchedulesAndSendsOnce(t *testing.T) {
	var got struct {
		idem string
		body map[string]interface{}
	}
	sending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got.idem = r.Header.Get("Idempotency-Key")
		got.body = nil
		_ = json.Unmarshal(raw, &got.body)
		if got.idem == "pedido-42" {
			w.Header().Set("Idempotent-Replayed", "true")
		}
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"id":"m-2","message_id":"<m-2@loja.com.br>","status":"queued","send_at":"2026-11-29T15:00:00Z"}`))
	}))
	t.Cleanup(sending.Close)
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/connection", 200, map[string]interface{}{"sending_available": true, "api": map[string]string{"base_url": sending.URL}})
	t.Setenv(EmailKeyEnv, "mws_live_secret")
	dir := t.TempDir()
	pdf := filepath.Join(dir, "nota.pdf")
	logo := filepath.Join(dir, "logo.png")
	os.WriteFile(pdf, []byte("%PDF-1.7 nota"), 0o600)
	os.WriteFile(logo, []byte("\x89PNG"), 0o600)

	out, _, err := run(t, srv, dir, "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--subject", "Nota", "--html", `<img src="cid:logo">`,
		"--attach", pdf, "--inline", "logo="+logo, "--send-at", "+2h", "--idempotency-key", "pedido-42")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := got.body["attachments"].([]interface{})
	if len(files) != 2 {
		t.Fatalf("attachments: %v", got.body["attachments"])
	}
	first, second := files[0].(map[string]interface{}), files[1].(map[string]interface{})
	if first["filename"] != "nota.pdf" || first["content_type"] != "application/pdf" || first["content"] != base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 nota")) || first["content_id"] != nil {
		t.Fatalf("the file: %v", first)
	}
	if second["content_id"] != "logo" || second["content_type"] != "image/png" {
		t.Fatalf("the inline image: %v", second)
	}
	at, err := time.Parse(time.RFC3339, got.body["send_at"].(string))
	if err != nil || at.Sub(time.Now()) < 119*time.Minute || at.Sub(time.Now()) > 121*time.Minute {
		t.Fatalf("send_at: %v %v", got.body["send_at"], err)
	}
	if got.idem != "pedido-42" || !strings.Contains(out, "Scheduled for") || !strings.Contains(out, "nothing was sent again") {
		t.Fatalf("idempotency %q, said %q", got.idem, out)
	}

	for _, bad := range [][]string{
		{"--send-at", "amanhã"},
		{"--send-at", "+73h"},
		{"--send-at", "+-1h"},
		{"--inline", logo},
		{"--attach", dir},
		{"--attach", filepath.Join(dir, "missing.pdf")},
	} {
		args := append([]string{"email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--subject", "x", "--text", "y"}, bad...)
		if _, _, err := run(t, srv, dir, args...); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	big := filepath.Join(dir, "big.bin")
	os.WriteFile(big, make([]byte, maxAttachmentBytes-5), 0o600)
	if _, _, err := run(t, srv, dir, "email", "send", "--from", "a@loja.com.br", "--to", "b@c.com", "--subject", "x", "--text", "y", "--attach", big, "--attach", pdf); err == nil || !strings.Contains(err.Error(), "10 MB") {
		t.Fatalf("a file over the limit: %v", err)
	}
}

func TestEmailMessageTellsTheTimelineInWords(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/messages/m-1", 200, map[string]interface{}{
		"id": "m-1", "accepted_at": "2026-11-29T10:00:00Z", "via": "api", "stream": "transactional", "subject": "Pedido", "from": "a@loja.com.br",
		"mail_from": "b@bnc.loja.com.br", "message_id_header": "m-1@loja.com.br", "size_bytes": 1000,
		"recipients": []map[string]interface{}{{"idx": 0, "address": "ana@c.com", "status": "bounced", "attempts": 1, "last_event_at": "2026-11-29T10:00:05Z", "last_detail": "550 5.1.1 unknown"}},
		"events": []map[string]interface{}{
			{"idx": 0, "type": "bounced", "occurred_at": "2026-11-29T10:00:05Z", "code": 550, "enhanced_code": "5.1.1", "response": "user unknown", "remote_host": "mx.c.com", "hard": true, "block": false, "asynchronous": false, "machine": false},
			{"idx": -1, "type": "clicked", "occurred_at": "2026-11-29T10:01:00Z", "url": "https://loja.com.br/p", "agent": "scanner", "machine": true, "hard": false, "block": false, "asynchronous": false},
		},
	})
	out, _, err := run(t, srv, t.TempDir(), "email", "message", "m-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"the address does not exist", "550 5.1.1 user unknown (mx.c.com)", "every recipient of this copy", "a link checker's fetch, not counted", "link: https://loja.com.br/p"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestEmailStatusSaysTheRatesBesideTheirLines(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/health", 200, map[string]interface{}{
		"tier": "new", "status": "restricted", "reason": "hard_bounce_rate", "status_since": "2026-11-29T10:00:00Z",
		"limits": map[string]int{"per_second": 2, "per_day": 500, "per_month": 5000}, "usage": map[string]int{"today": 120, "month": 900},
		"rates":      map[string]interface{}{"hard_bounce": 0.0421, "complaint": nil, "block": 0, "sample_day": 300, "sample_hour": 20},
		"thresholds": map[string]interface{}{"hard_bounce": map[string]float64{"alert": 0.02, "restrict": 0.04, "pause": 0.06}, "complaint": map[string]float64{"alert": 0.0008, "restrict": 0.001, "pause": 0.003}, "block": map[string]float64{"alert": 0.03, "restrict": 0.05, "pause": 0.1}},
	})
	out, _, err := run(t, srv, t.TempDir(), "email", "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RESTRICTED", "hard bounce rate", "500 a day, 5,000 a month", "4.21%", "6.00%", "0.30%"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestEmailCountsLikePeopleRead(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -5000: "-5,000"} {
		if got := thousands(n); got != want {
			t.Fatalf("%d: %q", n, got)
		}
	}
}
