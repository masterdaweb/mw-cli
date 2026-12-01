package cli

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEmailStatsCountsWholeDaysInTheReadersZone(t *testing.T) {
	saoPaulo, _ := time.LoadLocation("America/Sao_Paulo")
	now := time.Date(2026, 11, 29, 14, 37, 0, 0, time.UTC)
	from, to, g := statsWindow(7, saoPaulo, now)
	if g != "day" || !to.Equal(now) || !from.Equal(time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("7 days in São Paulo: %v %v %s", from.UTC(), to, g)
	}
	from, _, g = statsWindow(1, saoPaulo, now)
	if g != "hour" || !from.Equal(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("one day: %v %s", from.UTC(), g)
	}
}

func TestEmailStatsSaysTheRatesAndTheProviders(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.answer("GET /v1/email/stats", 200, map[string]interface{}{
		"from": "2026-11-23T03:00:00.000Z", "to": "2026-11-29T14:37:00.000Z", "granularity": "day", "time_zone": "America/Sao_Paulo",
		"totals": map[string]int{"sent": 1234, "delivered": 1200, "suppressed": 4, "hard_bounces": 12, "soft_bounces": 5, "blocks": 4,
			"complaints": 1, "deferrals": 30, "expired": 0, "opens": 400, "clicks": 80, "unsubscribes": 2, "rejected": 3},
		"rates": map[string]interface{}{"delivered": 0.972447, "bounced": 0.0170178, "complained": 0.000833333, "opened": 0.333333,
			"clicked": 0.0666667, "unsubscribed": 0.00166667},
		"series": []map[string]interface{}{
			{"at": "2026-11-28T03:00:00.000Z", "sent": 1000, "delivered": 980, "hard_bounces": 10, "soft_bounces": 0, "blocks": 0, "complaints": 1, "opens": 300, "clicks": 60},
		},
		"providers": map[string]interface{}{"since": "2026-11-26T14:37:00.000Z", "rows": []map[string]interface{}{
			{"provider": "gmail", "recipients": 800, "delivered": 790, "bounced": 8, "complained": 1, "pending": 2},
			{"provider": "other", "recipients": 0, "delivered": 0, "bounced": 0, "complained": 0, "pending": 0},
		}},
	})
	out, _, err := run(t, srv, t.TempDir(), "email", "stats", "--days", "7", "--tz", "America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values(f.last("GET /v1/email/stats").Query)
	if q.Get("time_zone") != "America/Sao_Paulo" || q.Get("granularity") != "day" || q.Get("from") == "" || q.Get("to") == "" {
		t.Fatalf("asked %v", q)
	}
	for _, want := range []string{"1,234", "97.24% of sent", "21 (1.70% of sent: 12 hard, 5 soft, 4 blocked)", "0.08% of delivered",
		"2026-11-28", "Gmail", "98.75%", "Others"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if _, _, err := run(t, srv, t.TempDir(), "email", "stats", "--days", "120"); err == nil {
		t.Fatal("120 days were taken")
	}
	if _, _, err := run(t, srv, t.TempDir(), "email", "stats", "--tz", "Mars/Olympus"); err == nil || !strings.Contains(err.Error(), "time zone") {
		t.Fatalf("a zone that is none: %v", err)
	}
}
