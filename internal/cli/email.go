package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/masterdaweb/mw-cli/internal/api"
	"github.com/spf13/cobra"
)

// EmailKeyEnv is where `mw email send` reads a sending key from when
// --key is not given: a sending key is not an API token, and never the
// signed-in one.
const EmailKeyEnv = "MW_EMAIL_KEY"

func emailCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "email",
		Aliases: []string{"mail"},
		Short:   "E-mail sending (API and SMTP): domains, keys, activity, suppressions, templates, the sandbox",
		Long: "Send from your applications over SMTP or the sending API. A domain is added and verified\n" +
			"once (`mw email domains add`), a key is made for each application (`mw email keys create`),\n" +
			"and `mw email` shows where things stand. A sandbox key captures mail instead of sending it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var health api.EmailHealth
			var domains []api.EmailDomain
			var conn api.EmailConnection
			if err := c.Do(ctx, "GET", "/email/health", nil, nil, &health); err != nil {
				return err
			}
			if err := c.Do(ctx, "GET", "/email/domains", nil, nil, &domains); err != nil {
				return err
			}
			if err := c.Do(ctx, "GET", "/email/connection", nil, nil, &conn); err != nil {
				return err
			}
			all := map[string]interface{}{"health": health, "domains": domains, "connection": conn}
			return a.print(all, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Sending\t%s\n", standingText(health))
				fmt.Fprintf(w, "Limits\t%s a day, %s a month — used %s today, %s this month\n",
					thousands(health.Limits.PerDay), thousands(health.Limits.PerMonth), thousands(health.Usage.Today), thousands(health.Usage.Month))
				fmt.Fprintf(w, "Domains\t%s\n", domainsSummary(domains))
				for _, l := range connectionLines(conn) {
					fmt.Fprintln(w, l)
				}
				if !conn.SendingAvailable {
					fmt.Fprintln(w, "\tSending is paused on the platform right now: live mail is refused for now, to be tried again. Sandbox keys work.")
				}
				switch {
				case len(domains) == 0:
					fmt.Fprintln(w, "\nNext: `mw email domains add <your domain>`.")
				case !anyVerified(domains):
					fmt.Fprintln(w, "\nNext: publish the records (`mw email domains show <domain>`), then `mw email domains check <domain> --wait`.")
				}
			})
		},
	}
	cmd.AddCommand(emailStatusCmd(a), emailDomainsCmd(a), emailKeysCmd(a), emailSendCmd(a), emailActivityCmd(a),
		emailMessageCmd(a), emailStatsCmd(a), emailSuppressionsCmd(a), emailTemplatesCmd(a), emailWebhooksCmd(a), emailSandboxCmd(a))
	return cmd
}

// count prints a whole number with thousands separators: 5,000.
func thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// pct prints a rate (0.0042) as people read it: 0.42%.
func ratePct(rate *float64) string {
	if rate == nil {
		return "—"
	}
	return strconv.FormatFloat(*rate*100, 'f', 2, 64) + "%"
}

func ratePctOf(v float64) string { return ratePct(&v) }

var standingWords = map[string]string{
	"active":     "active",
	"restricted": "RESTRICTED — sending slowed to a trickle",
	"paused":     "PAUSED — nothing goes out; queued mail is held for review",
}

func standingText(h api.EmailHealth) string {
	s := firstNonEmpty(standingWords[h.Status], h.Status)
	if h.Reason != nil && *h.Reason != "" && h.Status != "active" {
		s += " (" + strings.ReplaceAll(*h.Reason, "_", " ") + ")"
	}
	return s
}

func anyVerified(ds []api.EmailDomain) bool {
	for _, d := range ds {
		if d.Status == "VERIFIED" {
			return true
		}
	}
	return false
}

func domainsSummary(ds []api.EmailDomain) string {
	if len(ds) == 0 {
		return "none yet"
	}
	verified, waiting, degraded := 0, 0, 0
	for _, d := range ds {
		switch d.Status {
		case "VERIFIED":
			verified++
		case "DEGRADED":
			degraded++
		default:
			waiting++
		}
	}
	parts := []string{fmt.Sprintf("%d verified", verified)}
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for DNS", waiting))
	}
	if degraded > 0 {
		parts = append(parts, fmt.Sprintf("%d lost a record", degraded))
	}
	return strings.Join(parts, ", ")
}

func connectionLines(c api.EmailConnection) []string {
	var out []string
	if c.SMTP != nil {
		var ports []string
		for _, p := range c.SMTP.Ports {
			ports = append(ports, fmt.Sprintf("%d (%s)", p.Port, strings.ToUpper(p.Security)))
		}
		out = append(out, fmt.Sprintf("SMTP\t%s: %s — username %s, password a sending key", c.SMTP.Host, strings.Join(ports, ", "), c.SMTP.Username))
	}
	if c.API != nil && c.API.BaseURL != "" {
		out = append(out, fmt.Sprintf("Sending API\tPOST %s/v1/messages — Authorization: Bearer <sending key>", strings.TrimRight(c.API.BaseURL, "/")))
	}
	return out
}

func emailStatusCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Sending health: the account's standing, limits, usage and its bounce, complaint and block rates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var h api.EmailHealth
			if err := c.Do(cmd.Context(), "GET", "/email/health", nil, nil, &h); err != nil {
				return err
			}
			return a.print(h, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Standing\t%s\n", standingText(h))
				if h.StatusSince != nil && h.Status != "active" {
					fmt.Fprintf(w, "Since\t%s\n", whenZoned(*h.StatusSince))
				}
				fmt.Fprintf(w, "Limits\t%s a day, %s a month", thousands(h.Limits.PerDay), thousands(h.Limits.PerMonth))
				if h.Limits.PerSecond > 0 {
					fmt.Fprintf(w, ", %d a second", h.Limits.PerSecond)
				}
				fmt.Fprintln(w)
				fmt.Fprintf(w, "Used\t%s today, %s this month (UTC)\n", thousands(h.Usage.Today), thousands(h.Usage.Month))
				fmt.Fprintln(w)
				fmt.Fprintln(w, "RATE\tNOW\tWARN AT\tRESTRICT AT\tPAUSE AT")
				fmt.Fprintf(w, "hard bounces (24 h)\t%s\t%s\t%s\t%s\n", ratePct(h.Rates.HardBounce), ratePctOf(h.Thresholds.HardBounce.Alert), ratePctOf(h.Thresholds.HardBounce.Restrict), ratePctOf(h.Thresholds.HardBounce.Pause))
				fmt.Fprintf(w, "complaints (24 h)\t%s\t%s\t%s\t%s\n", ratePct(h.Rates.Complaint), ratePctOf(h.Thresholds.Complaint.Alert), ratePctOf(h.Thresholds.Complaint.Restrict), ratePctOf(h.Thresholds.Complaint.Pause))
				fmt.Fprintf(w, "blocks (1 h)\t%s\t%s\t%s\t%s\n", ratePct(h.Rates.Block), ratePctOf(h.Thresholds.Block.Alert), ratePctOf(h.Thresholds.Block.Restrict), ratePctOf(h.Thresholds.Block.Pause))
				if h.Rates.SampleDay < 200 {
					fmt.Fprintf(w, "\nWith %d attempts in 24 hours, counts are judged rather than rates.\n", h.Rates.SampleDay)
				}
			})
		},
	}
}

// ---- domains ----

func (a *App) emailDomains(ctx context.Context) ([]api.EmailDomain, error) {
	c, err := a.Client()
	if err != nil {
		return nil, err
	}
	var all []api.EmailDomain
	err = c.Do(ctx, "GET", "/email/domains", nil, nil, &all)
	return all, err
}

// emailDomain finds a domain by its id or its name, as added (ASCII or Unicode).
func (a *App) emailDomain(ctx context.Context, ref string) (*api.EmailDomain, error) {
	all, err := a.emailDomains(ctx)
	if err != nil {
		return nil, err
	}
	want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ref)), ".")
	for _, d := range all {
		if d.ID == ref || d.Domain == want || strings.ToLower(d.DisplayDomain) == want {
			d := d
			return &d, nil
		}
	}
	return nil, fmt.Errorf("no sending domain %s here (`mw email domains` lists them)", ref)
}

var recordPurposes = map[string]string{
	"dkim": "DKIM signature", "return_path": "return path (bounces)", "dmarc": "DMARC policy", "tracking": "tracking links (optional)",
}

func recordsTable(w *tabwriter.Writer, d api.EmailDomain) {
	fmt.Fprintln(w, "TYPE\tNAME\tVALUE\tSTATE\tFOR")
	for _, r := range d.Records {
		name, value := r.Name, r.Value
		if r.Presented != nil {
			name, value = firstNonEmpty(r.Presented.Name, "@"), r.Presented.Value
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Type, name, value, recordState(r), firstNonEmpty(recordPurposes[r.Purpose], r.Purpose))
	}
}

func recordState(r api.EmailDomainRecord) string {
	switch r.State {
	case "found":
		return "found"
	case "mismatch":
		return "WRONG VALUE"
	case "missing":
		return "to publish"
	case "unknown":
		return "DNS did not answer"
	default:
		return "not checked yet"
	}
}

func domainStatusText(d api.EmailDomain) string {
	switch d.Status {
	case "VERIFIED":
		return "verified"
	case "DEGRADED":
		return "LOST A RECORD — mail from it is refused until it is back"
	default:
		return "waiting for DNS"
	}
}

func emailDomainsCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "domains",
		Short: "Sending domains: add one, see the DNS records it needs, check them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			all, err := a.emailDomains(cmd.Context())
			if err != nil {
				return err
			}
			l := listing{headers: []string{"DOMAIN", "STATUS", "RECORDS", "TRACKING", "CHECKED"}, empty: "No sending domains yet: `mw email domains add <domain>`."}
			for _, d := range all {
				found, need := 0, 0
				for _, r := range d.Records {
					if r.Required {
						need++
						if r.State == "found" {
							found++
						}
					}
				}
				l.add(d.ID, d.DisplayDomain, domainStatusText(d), fmt.Sprintf("%d/%d", found, need), trackingText(d), whenPtr(d.LastCheckedAt))
			}
			return a.printList(all, l)
		},
	}

	add := &cobra.Command{
		Use:     "add <domain>",
		Short:   "Add a sending domain and print the DNS records to publish",
		Example: "  mw email domains add loja.com.br",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var d api.EmailDomain
			if err := c.Do(cmd.Context(), "POST", "/email/domains", nil, map[string]string{"domain": args[0]}, &d); err != nil {
				return err
			}
			return a.print(d, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Added %s (%s).\n\n", d.DisplayDomain, domainStatusText(d))
				recordsTable(w, d)
				fmt.Fprintln(w)
				switch {
				case d.DNSProvider != nil && d.DNSProvider.ID == "platform":
					fmt.Fprintf(w, "Its zone is on our DNS: `mw email domains setup %s` publishes them in one go.\n", d.Domain)
				case d.DNSProvider != nil && d.DNSProvider.ID != "unknown" && d.DNSProvider.Label != "":
					fmt.Fprintf(w, "Publish them at %s, where the domain's DNS is managed (names as its panel expects them),\n", d.DNSProvider.Label)
					if d.DNSProvider.ProxySwitch {
						fmt.Fprintln(w, "with its proxy switched off (DNS only) on each record,")
					}
				default:
					fmt.Fprintln(w, "Publish them where the domain's DNS is managed (names relative to the zone, as most panels expect),")
				}
				fmt.Fprintf(w, "then `mw email domains check %s --wait`.\n", d.Domain)
			})
		},
	}

	show := &cobra.Command{
		Use:   "show <domain>",
		Short: "A domain's records: what to publish, what DNS has, and what is wrong",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.emailDomain(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.print(d, func(w *tabwriter.Writer) { domainDetail(w, *d) })
		},
	}

	var wait bool
	var timeout time.Duration
	check := &cobra.Command{
		Use:   "check <domain>",
		Short: "Look at the domain's DNS now (its own nameservers); --wait keeps looking until it is verified",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			d, err := a.emailDomain(ctx, args[0])
			if err != nil {
				return err
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			deadline := time.Now().Add(timeout)
			for {
				var now api.EmailDomain
				if err := c.Do(ctx, "POST", "/email/domains/"+url.PathEscape(d.ID)+"/check", nil, nil, &now); err != nil {
					return err
				}
				if !wait || now.Status == "VERIFIED" || time.Now().After(deadline) {
					if wait && now.Status != "VERIFIED" {
						if err := a.print(now, func(w *tabwriter.Writer) { domainDetail(w, now) }); err != nil {
							return err
						}
						return fmt.Errorf("%s is not verified yet after %s: the records still to publish are above", now.DisplayDomain, timeout)
					}
					return a.print(now, func(w *tabwriter.Writer) { domainDetail(w, now) })
				}
				if !a.JSON {
					fmt.Fprintf(a.Err, "%s: %s — looking again in a moment…\n", now.DisplayDomain, domainsWaitingLine(now))
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(emailCheckEvery):
				}
			}
		},
	}
	check.Flags().BoolVar(&wait, "wait", false, "keep checking until the domain is verified")
	check.Flags().DurationVar(&timeout, "timeout", 15*time.Minute, "with --wait, how long to keep checking")

	setup := &cobra.Command{
		Use:   "setup <domain>",
		Short: "Publish the records in one go, when the domain's zone is on our DNS in this account",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.emailDomain(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var out api.EmailAutoSetup
			if err := c.Do(cmd.Context(), "POST", "/email/domains/"+url.PathEscape(d.ID)+"/auto-setup", nil, nil, &out); err != nil {
				return err
			}
			return a.print(out, func(w *tabwriter.Writer) {
				fmt.Fprintln(w, "RECORD\tOUTCOME")
				for _, r := range out.Records {
					fmt.Fprintf(w, "%s\t%s\n", r.Key, strings.ReplaceAll(r.Outcome, "_", " "))
				}
				fmt.Fprintf(w, "\n%s: %s.\n", out.Domain.DisplayDomain, domainStatusText(out.Domain))
			})
		},
	}

	var yes bool
	remove := &cobra.Command{
		Use:   "remove <domain>",
		Short: "Remove a sending domain: mail from it is refused from then on (its DNS records stay as they are)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.emailDomain(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !yes {
				ok, err := a.confirm(fmt.Sprintf("Remove %s? Mail from it is refused from then on. [y/N] ", d.DisplayDomain), "--yes")
				if err != nil || !ok {
					return err
				}
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			q := url.Values{"confirm": {d.Domain}}
			if err := c.Do(cmd.Context(), "DELETE", "/email/domains/"+url.PathEscape(d.ID), q, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]interface{}{"removed": d.Domain}, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "%s removed.\n", d.DisplayDomain)
			})
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "do not ask")

	var opens, clicks, branded string
	tracking := &cobra.Command{
		Use:     "tracking <domain>",
		Short:   "Open and click tracking, and the branded tracking name (links.<domain>)",
		Example: "  mw email domains tracking loja.com.br --clicks on --branded on",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]interface{}{}
			for flag, field := range map[string]string{"opens": "track_opens", "clicks": "track_clicks", "branded": "tracking"} {
				v := map[string]string{"opens": opens, "clicks": clicks, "branded": branded}[flag]
				if v == "" {
					continue
				}
				on, err := parseOnOff(v)
				if err != nil {
					return fmt.Errorf("--%s: %w", flag, err)
				}
				body[field] = on
			}
			d, err := a.emailDomain(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if len(body) == 0 {
				return a.print(d, func(w *tabwriter.Writer) { fmt.Fprintf(w, "%s\t%s\n", d.DisplayDomain, trackingText(*d)) })
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var now api.EmailDomain
			if err := c.Do(cmd.Context(), "PATCH", "/email/domains/"+url.PathEscape(d.ID), nil, body, &now); err != nil {
				return err
			}
			return a.print(now, func(w *tabwriter.Writer) { fmt.Fprintf(w, "%s\t%s\n", now.DisplayDomain, trackingText(now)) })
		},
	}
	tracking.Flags().StringVar(&opens, "opens", "", "on or off: count opens (a pixel in the HTML)")
	tracking.Flags().StringVar(&clicks, "clicks", "", "on or off: count clicks (links go through the tracking name)")
	tracking.Flags().StringVar(&branded, "branded", "", "on or off: tracked links use links.<domain> (needs its CNAME)")

	cmd.AddCommand(add, show, check, setup, remove, tracking)
	return cmd
}

// emailCheckEvery is how often `check --wait` looks again (the API answers
// from its last look inside 30 s anyway).
var emailCheckEvery = 15 * time.Second

func parseOnOff(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "yes", "true", "1":
		return true, nil
	case "off", "no", "false", "0":
		return false, nil
	}
	return false, errors.New("say on or off")
}

func trackingText(d api.EmailDomain) string {
	var on []string
	if d.TrackOpens {
		on = append(on, "opens")
	}
	if d.TrackClicks {
		on = append(on, "clicks")
	}
	s := "off"
	if len(on) > 0 {
		s = strings.Join(on, " and ")
	}
	if d.TrackingEnabled && d.TrackingHostState != "" && d.TrackingHostState != "off" {
		s += ", branded name " + strings.ReplaceAll(d.TrackingHostState, "_", " ")
	}
	return s
}

func domainsWaitingLine(d api.EmailDomain) string {
	var missing []string
	for _, r := range d.Records {
		if r.Required && r.State != "found" {
			missing = append(missing, firstNonEmpty(recordPurposes[r.Purpose], r.Purpose)+" "+recordState(r))
		}
	}
	if len(missing) == 0 {
		return domainStatusText(d)
	}
	return strings.Join(missing, "; ")
}

func domainDetail(w *tabwriter.Writer, d api.EmailDomain) {
	fmt.Fprintf(w, "Domain\t%s\n", d.DisplayDomain)
	if d.DisplayDomain != d.Domain {
		fmt.Fprintf(w, "As DNS writes it\t%s\n", d.Domain)
	}
	fmt.Fprintf(w, "Status\t%s\n", domainStatusText(d))
	fmt.Fprintf(w, "Tracking\t%s\n", trackingText(d))
	fmt.Fprintf(w, "Last checked\t%s\n", whenPtr(d.LastCheckedAt))
	fmt.Fprintln(w)
	recordsTable(w, d)
	var notes []string
	for _, r := range d.Records {
		for _, dg := range r.Diagnostics {
			if dg.Severity != "info" && dg.Code != "FOUND" && dg.Code != "MISSING" {
				notes = append(notes, fmt.Sprintf("%s: %s", firstNonEmpty(recordPurposes[r.Purpose], r.Purpose), dg.Message))
			}
		}
	}
	for _, dg := range d.ZoneDiagnostics {
		if dg.Severity != "info" {
			notes = append(notes, dg.Message)
		}
	}
	if len(notes) > 0 {
		fmt.Fprintln(w)
		for _, n := range notes {
			fmt.Fprintf(w, "! %s\n", n)
		}
	}
}

// ---- keys ----

func (a *App) emailKeys(ctx context.Context) ([]api.EmailKey, error) {
	c, err := a.Client()
	if err != nil {
		return nil, err
	}
	var all []api.EmailKey
	err = c.Do(ctx, "GET", "/email/keys", nil, nil, &all)
	return all, err
}

func (a *App) emailKey(ctx context.Context, ref string) (*api.EmailKey, error) {
	all, err := a.emailKeys(ctx)
	if err != nil {
		return nil, err
	}
	var found []api.EmailKey
	for _, k := range all {
		if k.ID == ref || k.Name == ref || k.KeyPrefix == ref {
			found = append(found, k)
		}
	}
	switch len(found) {
	case 1:
		return &found[0], nil
	case 0:
		return nil, fmt.Errorf("no sending key %s (`mw email keys` lists them)", ref)
	default:
		return nil, fmt.Errorf("%d keys are called %s: name one by its id (`mw email keys -o json`)", len(found), ref)
	}
}

func keyDomainsText(k api.EmailKey) string {
	if k.Mode == "sandbox" {
		return "— (sandbox)"
	}
	if len(k.Domains) == 0 {
		return "every verified domain"
	}
	var names []string
	for _, d := range k.Domains {
		names = append(names, d.Domain)
	}
	return strings.Join(names, ", ")
}

func emailKeysCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Sending keys: their mode, domains, expiry and last use (never the key itself)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			keys, err := a.emailKeys(cmd.Context())
			if err != nil {
				return err
			}
			l := listing{headers: []string{"NAME", "MODE", "PREFIX", "DOMAINS", "EXPIRES", "LAST USED"}, empty: "No sending keys yet: `mw email keys create <name>`."}
			for _, k := range keys {
				name := k.Name
				if k.App != nil {
					name += " (app " + firstNonEmpty(strPtr(k.App.ServiceName), "disconnected") + ")"
				}
				expires := whenPtr(k.ExpiresAt)
				if k.Expired {
					expires = "EXPIRED " + expires
				}
				l.add(k.ID, name, k.Mode, k.KeyPrefix+"…", keyDomainsText(k), expires, whenPtr(k.LastUsedAt))
			}
			return a.printList(keys, l)
		},
	}

	var sandbox, full bool
	var domains []string
	var expires string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a sending key; the key is shown this once",
		Example: "  mw email keys create loja-producao --domain loja.com.br\n" +
			"  mw email keys create ci --sandbox            # captured in the sandbox, never delivered",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			body := map[string]interface{}{"name": args[0], "mode": "live"}
			if sandbox {
				body["mode"] = "sandbox"
			}
			if full {
				body["access"] = "full"
			}
			if len(domains) > 0 {
				if sandbox {
					return errors.New("a sandbox key sends from any address: --domain is for live keys")
				}
				var ids []string
				for _, ref := range domains {
					d, err := a.emailDomain(ctx, ref)
					if err != nil {
						return err
					}
					ids = append(ids, d.ID)
				}
				body["domain_ids"] = ids
			}
			if expires != "" {
				t, err := endOfDay(expires)
				if err != nil {
					return errors.New("--expires is a date, like 2027-01-31")
				}
				body["expires_at"] = t.UTC().Format(time.RFC3339)
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var k api.NewEmailKey
			if err := c.Do(ctx, "POST", "/email/keys", nil, body, &k); err != nil {
				return err
			}
			var conn api.EmailConnection
			_ = c.Do(ctx, "GET", "/email/connection", nil, nil, &conn)
			return a.print(k, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Key %s (%s; %s).\n", k.Key.Name, k.Key.Mode, keyDomainsText(k.Key))
				if k.Key.ExpiresAt != nil && *k.Key.ExpiresAt != "" {
					fmt.Fprintf(w, "It works until %s.\n", whenZoned(*k.Key.ExpiresAt))
				}
				fmt.Fprintln(w, "The key is shown this once: keep it somewhere safe.")
				fmt.Fprintf(w, "  Key\t%s\n", k.Secret)
				for _, l := range connectionLines(conn) {
					fmt.Fprintln(w, "  "+l)
				}
				fmt.Fprintf(w, "  `%s=<the key> mw email send …` sends from here.\n", EmailKeyEnv)
			})
		},
	}
	create.Flags().BoolVar(&sandbox, "sandbox", false, "a sandbox key: what it sends is captured (`mw email sandbox`), never delivered")
	create.Flags().BoolVar(&full, "full", false, "full access (default: sending only)")
	create.Flags().StringArrayVar(&domains, "domain", nil, "a domain it may send from (repeat; default: every verified domain)")
	create.Flags().StringVar(&expires, "expires", "", "the last day it works, until 23:59:59 in this machine's time zone (TZ), e.g. 2027-01-31")

	rename := &cobra.Command{
		Use:   "rename <key> <new name>",
		Short: "Rename a sending key",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := a.emailKey(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var now api.EmailKey
			if err := c.Do(cmd.Context(), "PATCH", "/email/keys/"+url.PathEscape(k.ID), nil, map[string]string{"name": args[1]}, &now); err != nil {
				return err
			}
			return a.print(now, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Renamed to %s.\n", now.Name) })
		},
	}

	var yes bool
	revoke := &cobra.Command{
		Use:   "revoke <key>",
		Short: "Revoke a sending key: it stops at once, and there is no way back (make a new one)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := a.emailKey(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !yes {
				ok, err := a.confirm(fmt.Sprintf("Revoke %s (%s…)? What uses it stops sending at once. [y/N] ", k.Name, k.KeyPrefix), "--yes")
				if err != nil || !ok {
					return err
				}
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/email/keys/"+url.PathEscape(k.ID), nil, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]interface{}{"revoked": k.ID}, func(w *tabwriter.Writer) { fmt.Fprintf(w, "%s revoked.\n", k.Name) })
		},
	}
	revoke.Flags().BoolVar(&yes, "yes", false, "do not ask")

	cmd.AddCommand(create, rename, revoke)
	return cmd
}

func strPtr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---- send ----

// sendResult is the sending API's answer: the message taken, and the
// recipients it will not go to.
type sendResult struct {
	ID         string `json:"id"`
	MessageID  string `json:"message_id"`
	Status     string `json:"status"`
	SendAt     string `json:"send_at,omitempty"`
	Replayed   bool   `json:"replayed,omitempty"`
	Suppressed []struct {
		Address string `json:"address"`
		Reason  string `json:"reason"`
	} `json:"suppressed,omitempty"`
}

// sendRefusal is how the sending API refuses: `{"error": {code, message, field}}`.
type sendRefusal struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	} `json:"error"`
}

func emailSendCmd(a *App) *cobra.Command {
	var from, subject, text, textFile, html, htmlFile, replyTo, template, data, stream, key, apiURL, sendAt, idemKey string
	var to, cc, bcc, headers, attach, inline []string
	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send a message through the sending API, with a sending key (" + EmailKeyEnv + ")",
		Example: "  " + EmailKeyEnv + "=mws_test_… mw email send --from app@loja.com.br --to ana@exemplo.com --subject Oi --text 'Olá'\n" +
			"  mw email send --from app@loja.com.br --to ana@exemplo.com --template pedido-confirmado --data '{\"pedido\":42}'\n" +
			"  mw email send --from app@loja.com.br --to ana@exemplo.com --subject Nota --text 'Segue a nota.' --attach nota.pdf --send-at +2h",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			key = firstNonEmpty(key, os.Getenv(EmailKeyEnv))
			if key == "" {
				return fmt.Errorf("a sending key is needed: --key, or %s (`mw email keys create` makes one)", EmailKeyEnv)
			}
			if from == "" || len(to) == 0 {
				return errors.New("--from and at least one --to are needed")
			}
			msg := map[string]interface{}{"from": from, "to": to}
			if len(cc) > 0 {
				msg["cc"] = cc
			}
			if len(bcc) > 0 {
				msg["bcc"] = bcc
			}
			if replyTo != "" {
				msg["reply_to"] = replyTo
			}
			if stream != "" {
				msg["stream"] = stream
			}
			if len(headers) > 0 {
				h := map[string]string{}
				for _, kv := range headers {
					k, v, ok := strings.Cut(kv, "=")
					if !ok || strings.TrimSpace(k) == "" {
						return fmt.Errorf("--header %q: write it as Name=value", kv)
					}
					h[strings.TrimSpace(k)] = v
				}
				msg["headers"] = h
			}
			if template != "" {
				if subject != "" || text != "" || textFile != "" || html != "" || htmlFile != "" {
					return errors.New("with --template the template writes the subject and the body: leave out --subject, --text and --html")
				}
				if looksLikeUUID(template) {
					msg["template_id"] = template
				} else {
					msg["template_alias"] = template
				}
				if data != "" {
					obj, err := jsonObjectArg(data)
					if err != nil {
						return fmt.Errorf("--data: %w", err)
					}
					msg["template_data"] = obj
				}
			} else {
				if data != "" {
					return errors.New("--data fills a template: name it with --template")
				}
				if subject == "" {
					return errors.New("--subject is needed (or --template)")
				}
				msg["subject"] = subject
				t, err := textOrFile(text, textFile)
				if err != nil {
					return err
				}
				h, err := textOrFile(html, htmlFile)
				if err != nil {
					return err
				}
				if t == "" && h == "" {
					return errors.New("a body is needed: --text, --html, or their -file forms")
				}
				if t != "" {
					msg["text"] = t
				}
				if h != "" {
					msg["html"] = h
				}
			}
			files, err := attachmentsArg(attach, inline)
			if err != nil {
				return err
			}
			if len(files) > 0 {
				msg["attachments"] = files
			}
			if sendAt != "" {
				at, err := sendAtArg(sendAt, time.Now())
				if err != nil {
					return err
				}
				msg["send_at"] = at
			}
			base := apiURL
			if base == "" {
				c, err := a.Client()
				if err != nil {
					return err
				}
				var conn api.EmailConnection
				if err := c.Do(ctx, "GET", "/email/connection", nil, nil, &conn); err != nil {
					return err
				}
				if conn.API == nil || conn.API.BaseURL == "" {
					return errors.New("this platform has no sending API configured")
				}
				base = conn.API.BaseURL
			}
			res, err := postMessage(ctx, base, key, idemKey, msg)
			if err != nil {
				return err
			}
			return a.print(res, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Accepted\t%s (%s)\n", res.ID, res.Status)
				fmt.Fprintf(w, "Message-ID\t%s\n", res.MessageID)
				if res.SendAt != "" {
					fmt.Fprintf(w, "Scheduled for\t%s\n", res.SendAt)
				}
				if res.Replayed {
					fmt.Fprintln(w, "This key was already used for this message: that first answer is shown, nothing was sent again.")
				}
				for _, s := range res.Suppressed {
					fmt.Fprintf(w, "Not sent to\t%s (%s)\n", s.Address, strings.ReplaceAll(s.Reason, "_", " "))
				}
				if strings.HasPrefix(key, "mws_test_") {
					fmt.Fprintln(w, "A sandbox key: it was captured, not delivered — `mw email sandbox` shows it.")
				} else {
					fmt.Fprintf(w, "`mw email message %s` follows it.\n", res.ID)
				}
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&from, "from", "", "the sender: an address of a verified domain (\"Loja <app@loja.com.br>\" works too)")
	f.StringArrayVar(&to, "to", nil, "a recipient (repeat)")
	f.StringArrayVar(&cc, "cc", nil, "a copy recipient (repeat)")
	f.StringArrayVar(&bcc, "bcc", nil, "a hidden copy recipient (repeat)")
	f.StringVar(&replyTo, "reply-to", "", "where replies go")
	f.StringVar(&subject, "subject", "", "the subject")
	f.StringVar(&text, "text", "", "the plain-text body")
	f.StringVar(&textFile, "text-file", "", "the plain-text body, from a file")
	f.StringVar(&html, "html", "", "the HTML body")
	f.StringVar(&htmlFile, "html-file", "", "the HTML body, from a file")
	f.StringVar(&template, "template", "", "a template's alias or id: it writes the subject and the body")
	f.StringVar(&data, "data", "", "the template's data: a JSON object, or @file.json")
	f.StringVar(&stream, "stream", "", "transactional (default) or broadcast (one recipient; an unsubscribe link is added)")
	f.StringArrayVar(&headers, "header", nil, "an extra header, Name=value (repeat)")
	f.StringArrayVar(&attach, "attach", nil, "attach a file (repeat; up to 25 files, about 7 MB in all: the message is held to 10 MB once encoded)")
	f.StringArrayVar(&inline, "inline", nil, "an inline image the HTML shows as cid:<id>, as <id>=<file> (repeat)")
	f.StringVar(&sendAt, "send-at", "", "hold it until then, at most 72 hours ahead: an RFC 3339 time or +<duration> (+90m, +2h)")
	f.StringVar(&idemKey, "idempotency-key", "", "send it once whatever the retries: the same key and message within a day are not sent again")
	f.StringVar(&key, "key", "", "the sending key (default: "+EmailKeyEnv+")")
	f.StringVar(&apiURL, "sending-api", "", "the sending API's base URL (default: the one `mw email` names)")
	return cmd
}

func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}

func textOrFile(inline, file string) (string, error) {
	if inline != "" && file != "" {
		return "", errors.New("give the body inline or as a file, not both")
	}
	if file == "" {
		return inline, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// jsonObjectArg reads a JSON object given inline or as @file.
func jsonObjectArg(v string) (map[string]interface{}, error) {
	raw := []byte(v)
	if strings.HasPrefix(v, "@") {
		b, err := os.ReadFile(strings.TrimPrefix(v, "@"))
		if err != nil {
			return nil, err
		}
		raw = b
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, errors.New("not a JSON object")
	}
	return obj, nil
}

// maxAttachmentBytes is how much --attach and --inline read in all: a message
// is held to 10 MB once encoded, and base64 makes a file a third larger.
const maxAttachmentBytes = 7 << 20

// attachmentsArg reads --attach files and --inline <content-id>=<file> images.
func attachmentsArg(attach, inline []string) ([]map[string]string, error) {
	var out []map[string]string
	var total int64
	read := func(path string) (map[string]string, error) {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory", path)
		}
		total += info.Size()
		if total > maxAttachmentBytes {
			return nil, fmt.Errorf("the files come to %s: a message carries at most 10 MB once encoded, about 7 MB of files", humanBytes(total))
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(path)
		file := map[string]string{"filename": name, "content": base64.StdEncoding.EncodeToString(b)}
		if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); ct != "" {
			file["content_type"] = ct
		}
		return file, nil
	}
	for _, path := range attach {
		file, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("--attach: %w", err)
		}
		out = append(out, file)
	}
	for _, v := range inline {
		id, path, ok := strings.Cut(v, "=")
		if !ok || strings.TrimSpace(id) == "" || path == "" {
			return nil, fmt.Errorf("--inline %q: write it as <content-id>=<file>, and show it in the HTML as cid:<content-id>", v)
		}
		file, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("--inline: %w", err)
		}
		file["content_id"] = strings.TrimSpace(id)
		out = append(out, file)
	}
	if len(out) > 25 {
		return nil, fmt.Errorf("%d files: a message carries at most 25", len(out))
	}
	return out, nil
}

// sendAtArg reads --send-at: an RFC 3339 time, or +<duration> from now.
func sendAtArg(v string, now time.Time) (string, error) {
	v = strings.TrimSpace(v)
	var at time.Time
	if strings.HasPrefix(v, "+") {
		d, err := time.ParseDuration(v[1:])
		if err != nil || d <= 0 {
			return "", fmt.Errorf("--send-at %q: +<duration> is like +90m or +2h", v)
		}
		at = now.Add(d)
	} else {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return "", fmt.Errorf("--send-at %q: an RFC 3339 time (2026-12-01T09:00:00-03:00) or +<duration> (+2h)", v)
		}
		at = t
	}
	if at.After(now.Add(72 * time.Hour)) {
		return "", fmt.Errorf("--send-at %q: at most 72 hours ahead", v)
	}
	return at.UTC().Format(time.RFC3339), nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// postMessage sends one message to the sending API with a sending key, under
// an Idempotency-Key when one is given.
func postMessage(ctx context.Context, base, key, idemKey string, msg map[string]interface{}) (*sendResult, error) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("the sending API did not answer: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var r sendRefusal
		if json.Unmarshal(body, &r) == nil && r.Error.Code != "" {
			msg := fmt.Sprintf("%s (%s)", r.Error.Message, r.Error.Code)
			if r.Error.Field != "" {
				msg += ": " + r.Error.Field
			}
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("the sending API answered %s", res.Status)
	}
	var out sendResult
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("the sending API answered something unexpected: %w", err)
	}
	out.Replayed = res.Header.Get("Idempotent-Replayed") == "true"
	return &out, nil
}

// ---- activity ----

func emailActivityCmd(a *App) *cobra.Command {
	var to, status, before string
	var limit int
	cmd := &cobra.Command{
		Use:     "activity",
		Aliases: []string{"log"},
		Short:   "What live keys sent, recipient by recipient, newest first",
		Example: "  mw email activity --to ana@exemplo.com\n  mw email activity --status bounced",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			q := url.Values{}
			if to != "" {
				q.Set("recipient", to)
			}
			if status != "" {
				q.Set("status", status)
			}
			if before != "" {
				q.Set("before", before)
			}
			if limit > 0 {
				q.Set("limit", strconv.Itoa(limit))
			}
			var page api.EmailLogPage
			if err := c.Do(cmd.Context(), "GET", "/email/messages", q, nil, &page); err != nil {
				return err
			}
			l := listing{headers: []string{"MESSAGE", "WHEN", "TO", "STATUS", "SUBJECT", "LAST REPLY"}, empty: "Nothing sent in that window."}
			for _, r := range page.Rows {
				l.add(r.MessageID, r.MessageID, when(r.LastEventAt), r.Recipient, r.Status, clip(r.Subject, 32), clip(r.LastDetail, 48))
			}
			if err := a.printList(page, l); err != nil {
				return err
			}
			if page.NextBefore != nil && !a.JSON && !a.Quiet {
				fmt.Fprintf(a.Err, "More: --before %s\n", *page.NextBefore)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "only this recipient (an exact address)")
	cmd.Flags().StringVar(&status, "status", "", "only this fate: queued, delivered, deferred, bounced, complained, suppressed, dropped, expired")
	cmd.Flags().StringVar(&before, "before", "", "the page after this cursor (printed under a full page)")
	cmd.Flags().IntVar(&limit, "limit", 0, "how many rows (default: the API's)")
	return cmd
}

var eventWords = map[string]string{
	"queued": "queued", "delivered": "delivered", "deferred": "deferred (will retry)", "bounced": "bounced",
	"complained": "marked as spam", "suppressed": "not sent (suppressed)", "dropped": "dropped", "expired": "gave up retrying",
	"opened": "opened", "clicked": "clicked", "unsubscribed": "unsubscribed",
}

func emailMessageCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "message <id>",
		Short: "One sent message: its recipients and what happened to each, the servers' replies verbatim",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var m api.EmailLogMessage
			if err := c.Do(cmd.Context(), "GET", "/email/messages/"+url.PathEscape(args[0]), nil, nil, &m); err != nil {
				return err
			}
			return a.print(m, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Subject\t%s\n", m.Subject)
				fmt.Fprintf(w, "From\t%s\n", m.From)
				fmt.Fprintf(w, "Accepted\t%s (%s, %s)\n", whenZoned(m.AcceptedAt), m.Via, m.Stream)
				if m.Key != nil {
					fmt.Fprintf(w, "Key\t%s\n", m.Key.Name)
				}
				fmt.Fprintf(w, "Message-ID\t%s\n", m.MessageIDHeader)
				fmt.Fprintln(w)
				byIdx := map[int]string{}
				fmt.Fprintln(w, "RECIPIENT\tSTATUS\tATTEMPTS\tLAST REPLY")
				for _, r := range m.Recipients {
					byIdx[r.Idx] = r.Address
					fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", r.Address, r.Status, r.Attempts, orDash(r.LastDetail))
				}
				fmt.Fprintln(w)
				events := append([]api.EmailLogEvent(nil), m.Events...)
				sort.SliceStable(events, func(i, j int) bool { return events[i].OccurredAt < events[j].OccurredAt })
				for _, e := range events {
					who := firstNonEmpty(byIdx[e.Idx], "every recipient of this copy")
					line := fmt.Sprintf("%s  %s  %s", whenSeconds(e.OccurredAt), who, firstNonEmpty(eventWords[e.Type], e.Type))
					if e.Machine {
						line += " (a link checker's fetch, not counted)"
					} else if e.Agent != nil && *e.Agent == "proxy" && e.Type == "opened" {
						line += " (through the provider's image proxy)"
					}
					if e.Block {
						line += " — a block: the sender's reputation or policy, not the address"
					} else if e.Hard {
						line += " — the address does not exist"
					}
					fmt.Fprintln(w, line)
					if reply := serverReply(e); reply != "" {
						fmt.Fprintf(w, "    %s%s\n", reply, hostSuffix(e))
					}
					if e.URL != nil && *e.URL != "" {
						fmt.Fprintf(w, "    link: %s\n", *e.URL)
					}
				}
			})
		},
	}
}

func whenSeconds(iso string) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// serverReply is the receiving server's reply, its enhanced code said once.
func serverReply(e api.EmailLogEvent) string {
	words := strings.TrimSpace(strPtr(e.Response))
	var parts []string
	if e.Code != nil {
		parts = append(parts, strconv.Itoa(*e.Code))
	}
	if e.EnhancedCode != nil && *e.EnhancedCode != "" && !strings.HasPrefix(words, *e.EnhancedCode) {
		parts = append(parts, *e.EnhancedCode)
	}
	if words != "" {
		parts = append(parts, words)
	}
	return strings.Join(parts, " ")
}

func hostSuffix(e api.EmailLogEvent) string {
	if e.RemoteHost == nil || *e.RemoteHost == "" {
		return ""
	}
	return " (" + *e.RemoteHost + ")"
}

// ---- suppressions ----

func emailSuppressionsCmd(a *App) *cobra.Command {
	var search, reason string
	cmd := &cobra.Command{
		Use:   "suppressions",
		Short: "Addresses the account's mail no longer goes to (hard bounces, spam complaints, unsubscribes, by hand)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			q := url.Values{}
			if search != "" {
				q.Set("q", search)
			}
			if reason != "" {
				q.Set("reason", reason)
			}
			var page api.EmailSuppressionPage
			if err := c.Do(cmd.Context(), "GET", "/email/suppressions", q, nil, &page); err != nil {
				return err
			}
			l := listing{headers: []string{"ADDRESS", "REASON", "SINCE", "DETAIL"}, empty: "No suppressed addresses."}
			for _, s := range page.Suppressions {
				r := strings.ReplaceAll(s.Reason, "_", " ")
				if !s.Removable {
					r += " (only support lifts it)"
				}
				l.add(s.Address, s.Address, r, when(s.CreatedAt), clip(orDashPtr(s.Detail), 48))
			}
			return a.printList(page, l)
		},
	}
	cmd.Flags().StringVar(&search, "search", "", "addresses containing this")
	cmd.Flags().StringVar(&reason, "reason", "", "only this reason: hard_bounce, complaint, unsubscribe, manual")

	add := &cobra.Command{
		Use:   "add <address>...",
		Short: "Stop sending to addresses (an address already listed keeps its reason)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var out api.EmailSuppressionsAdded
			if err := c.Do(cmd.Context(), "POST", "/email/suppressions", nil, map[string]interface{}{"addresses": args}, &out); err != nil {
				return err
			}
			return a.print(out, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "%d added, %d already listed.\n", out.Added, out.Already)
			})
		},
	}
	remove := &cobra.Command{
		Use:   "remove <address>",
		Short: "Send to an address again (a hard bounce comes back if the address still does not exist)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/email/suppressions/"+url.PathEscape(args[0]), nil, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]string{"removed": args[0]}, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "%s is sent to again.\n", args[0])
			})
		},
	}
	cmd.AddCommand(add, remove)
	return cmd
}

// ---- templates ----

func (a *App) emailTemplate(ctx context.Context, ref string) (*api.EmailTemplate, error) {
	c, err := a.Client()
	if err != nil {
		return nil, err
	}
	id := ref
	if !looksLikeUUID(ref) {
		var all []api.EmailTemplate
		if err := c.Do(ctx, "GET", "/email/templates", nil, nil, &all); err != nil {
			return nil, err
		}
		id = ""
		for _, t := range all {
			if (t.Alias != nil && *t.Alias == ref) || t.Name == ref {
				id = t.ID
				break
			}
		}
		if id == "" {
			return nil, fmt.Errorf("no template %s (`mw email templates` lists them)", ref)
		}
	}
	var t api.EmailTemplate
	if err := c.Do(ctx, "GET", "/email/templates/"+url.PathEscape(id), nil, nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func emailTemplatesCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "templates",
		Short: "Message templates (Handlebars): the application sends their alias and data",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var all []api.EmailTemplate
			if err := c.Do(cmd.Context(), "GET", "/email/templates", nil, nil, &all); err != nil {
				return err
			}
			l := listing{headers: []string{"ALIAS", "NAME", "VERSION", "SUBJECT", "EDITED"}, empty: "No templates yet: `mw email templates create <name> --subject … --html-file …`."}
			for _, t := range all {
				l.add(t.ID, orDashPtr(t.Alias), t.Name, strconv.Itoa(t.CurrentVersion), clip(t.Subject, 40), when(t.UpdatedAt))
			}
			return a.printList(all, l)
		},
	}

	show := &cobra.Command{
		Use:   "show <alias or id>",
		Short: "A template's current subject, HTML and text, and its versions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := a.emailTemplate(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.print(t, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Name\t%s\n", t.Name)
				fmt.Fprintf(w, "Alias\t%s\n", orDashPtr(t.Alias))
				fmt.Fprintf(w, "Version\t%d (of %d kept)\n", t.CurrentVersion, len(t.Versions))
				fmt.Fprintf(w, "Subject\t%s\n", t.Subject)
			}); err != nil {
				return err
			}
			a.bodies(t.HTML, t.Text)
			return nil
		},
	}

	var subject, htmlFile, textFile, alias, name string
	create := &cobra.Command{
		Use:     "create <name>",
		Short:   "Make a template from a subject and an HTML and/or text file",
		Example: "  mw email templates create 'Pedido confirmado' --alias pedido-confirmado --subject 'Pedido {{pedido}}' --html-file pedido.html",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := templateBody(subject, htmlFile, textFile)
			if err != nil {
				return err
			}
			if body["subject"] == nil {
				return errors.New("--subject is needed")
			}
			body["name"] = args[0]
			if alias != "" {
				body["alias"] = alias
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var t api.EmailTemplate
			if err := c.Do(cmd.Context(), "POST", "/email/templates", nil, body, &t); err != nil {
				return err
			}
			return a.print(t, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Template %s made (version %d).\n", t.Name, t.CurrentVersion)
				ref := t.ID
				if t.Alias != nil {
					ref = *t.Alias
				}
				fmt.Fprintf(w, "Send with it: mw email send --from … --to … --template %s --data '{…}'\n", ref)
			})
		},
	}
	update := &cobra.Command{
		Use:   "update <alias or id>",
		Short: "Change a template: a new subject, HTML or text makes a new version, current from now on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := templateBody(subject, htmlFile, textFile)
			if err != nil {
				return err
			}
			if name != "" {
				body["name"] = name
			}
			if len(body) == 0 {
				return errors.New("nothing to change: --name, --subject, --html-file or --text-file")
			}
			t, err := a.emailTemplate(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var now api.EmailTemplate
			if err := c.Do(cmd.Context(), "PATCH", "/email/templates/"+url.PathEscape(t.ID), nil, body, &now); err != nil {
				return err
			}
			return a.print(now, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "%s is at version %d.\n", now.Name, now.CurrentVersion)
			})
		},
	}
	for _, c := range []*cobra.Command{create, update} {
		c.Flags().StringVar(&subject, "subject", "", "the subject (Handlebars)")
		c.Flags().StringVar(&htmlFile, "html-file", "", "the HTML body, from a file (Handlebars)")
		c.Flags().StringVar(&textFile, "text-file", "", "the plain-text body, from a file (Handlebars)")
	}
	create.Flags().StringVar(&alias, "alias", "", "the name an application sends it by (lowercase letters, digits, - and _)")
	update.Flags().StringVar(&name, "name", "", "a new name")

	var data string
	preview := &cobra.Command{
		Use:   "preview <alias or id>",
		Short: "Render a template's current version with sample data: what the sending API would write",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := a.emailTemplate(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body := map[string]interface{}{"subject": t.Subject}
			if t.HTML != nil {
				body["html"] = *t.HTML
			}
			if t.Text != nil {
				body["text"] = *t.Text
			}
			if data != "" {
				obj, err := jsonObjectArg(data)
				if err != nil {
					return fmt.Errorf("--data: %w", err)
				}
				body["data"] = obj
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var p api.EmailTemplatePreview
			if err := c.Do(cmd.Context(), "POST", "/email/templates/preview", nil, body, &p); err != nil {
				return err
			}
			if err := a.print(p, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Subject\t%s\n", p.Subject) }); err != nil {
				return err
			}
			a.bodies(p.HTML, p.Text)
			return nil
		},
	}
	preview.Flags().StringVar(&data, "data", "", "sample data: a JSON object, or @file.json")

	var yes bool
	del := &cobra.Command{
		Use:   "delete <alias or id>",
		Short: "Remove a template: messages that name it are refused from then on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := a.emailTemplate(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !yes {
				ok, err := a.confirm(fmt.Sprintf("Remove the template %s? Messages naming it are refused from then on. [y/N] ", t.Name), "--yes")
				if err != nil || !ok {
					return err
				}
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/email/templates/"+url.PathEscape(t.ID), nil, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]string{"deleted": t.ID}, func(w *tabwriter.Writer) { fmt.Fprintf(w, "%s removed.\n", t.Name) })
		},
	}
	del.Flags().BoolVar(&yes, "yes", false, "do not ask")

	cmd.AddCommand(show, create, update, preview, del)
	return cmd
}

func templateBody(subject, htmlFile, textFile string) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	if subject != "" {
		body["subject"] = subject
	}
	for field, file := range map[string]string{"html": htmlFile, "text": textFile} {
		if file == "" {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		body[field] = string(b)
	}
	return body, nil
}

// ---- webhooks ----

func emailWebhooksCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "webhooks",
		Short: "Where message events are sent (delivered, bounced, complained, opened, clicked…), signed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var all []api.EmailWebhook
			if err := c.Do(cmd.Context(), "GET", "/email/webhooks", nil, nil, &all); err != nil {
				return err
			}
			l := listing{headers: []string{"ID", "URL", "EVENTS", "ON"}, empty: "No webhooks: `mw email webhooks add <https url> --event email.bounced`."}
			for _, h := range all {
				l.add(h.ID, h.ID, h.URL, strings.Join(h.Events, ","), yesNo(h.Enabled))
			}
			return a.printList(all, l)
		},
	}
	var events []string
	var description string
	add := &cobra.Command{
		Use:     "add <https url>",
		Short:   "Add an endpoint; its signing secret is shown this once",
		Example: "  mw email webhooks add https://loja.com.br/hooks/email --event email.bounced --event email.complained",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(events) == 0 {
				return errors.New("at least one --event: email.delivered, email.bounced, email.deferred, email.complained, email.suppressed, email.expired, email.dropped, email.unsubscribed, email.opened, email.clicked")
			}
			body := map[string]interface{}{"url": args[0], "events": events}
			if description != "" {
				body["description"] = description
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var h api.NewEmailWebhook
			if err := c.Do(cmd.Context(), "POST", "/email/webhooks", nil, body, &h); err != nil {
				return err
			}
			return a.print(h, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Endpoint %s added (%s).\n", h.URL, strings.Join(h.Events, ", "))
				fmt.Fprintln(w, "Its signing secret is shown this once: the receiver checks MW-Signature with it.")
				fmt.Fprintf(w, "  Secret\t%s\n", h.Secret)
			})
		},
	}
	add.Flags().StringArrayVar(&events, "event", nil, "an event to send (repeat)")
	add.Flags().StringVar(&description, "description", "", "what it is for")

	var yes bool
	remove := &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove an endpoint",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				ok, err := a.confirm(fmt.Sprintf("Remove the endpoint %s? [y/N] ", args[0]), "--yes")
				if err != nil || !ok {
					return err
				}
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/email/webhooks/"+url.PathEscape(args[0]), nil, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]string{"removed": args[0]}, func(w *tabwriter.Writer) { fmt.Fprintln(w, "Removed.") })
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "do not ask")
	test := &cobra.Command{
		Use:   "test <id>",
		Short: "Send a signed test event to the endpoint now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var r api.EmailWebhookTest
			if err := c.Do(cmd.Context(), "POST", "/email/webhooks/"+url.PathEscape(args[0])+"/test", nil, nil, &r); err != nil {
				return err
			}
			if err := a.print(r, func(w *tabwriter.Writer) {
				if r.OK {
					fmt.Fprintf(w, "Delivered: the endpoint answered %d in %d ms.\n", derefInt(r.Status), r.MS)
				} else {
					fmt.Fprintf(w, "Not delivered: %s\n", firstNonEmpty(strPtr(r.Error), fmt.Sprintf("the endpoint answered %d", derefInt(r.Status))))
				}
			}); err != nil {
				return err
			}
			if !r.OK {
				return errors.New("the test event was not delivered")
			}
			return nil
		},
	}
	cmd.AddCommand(add, remove, test)
	return cmd
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// ---- sandbox ----

func emailSandboxCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sandbox",
		Short: "What sandbox keys sent: captured, never delivered (for development and tests)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			var page api.EmailSandboxPage
			if err := c.Do(cmd.Context(), "GET", "/email/sandbox/messages", nil, nil, &page); err != nil {
				return err
			}
			l := listing{headers: []string{"ID", "RECEIVED", "FROM", "TO", "SUBJECT"}, empty: "The sandbox is empty: send with a sandbox key (`mw email keys create ci --sandbox`)."}
			for _, m := range page.Messages {
				l.add(m.ID, m.ID, when(m.ReceivedAt), clip(m.From, 28), clip(strings.Join(m.RcptTo, ", "), 32), clip(m.Subject, 40))
			}
			return a.printList(page, l)
		},
	}
	var raw bool
	show := &cobra.Command{
		Use:   "show <id>",
		Short: "A captured message (--raw: its source, byte for byte)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			if raw {
				_, err := c.Download(cmd.Context(), "/email/sandbox/messages/"+url.PathEscape(args[0])+"/raw", nil, a.Out)
				return err
			}
			var m api.EmailSandboxDetail
			if err := c.Do(cmd.Context(), "GET", "/email/sandbox/messages/"+url.PathEscape(args[0]), nil, nil, &m); err != nil {
				return err
			}
			if err := a.print(m, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "Subject\t%s\n", m.Subject)
				fmt.Fprintf(w, "From\t%s\n", m.From)
				fmt.Fprintf(w, "To\t%s\n", m.To)
				fmt.Fprintf(w, "Envelope\t%s → %s\n", m.MailFrom, strings.Join(m.RcptTo, ", "))
				fmt.Fprintf(w, "Received\t%s (%s)\n", whenZoned(m.ReceivedAt), m.Via)
			}); err != nil {
				return err
			}
			if m.Text == nil || *m.Text == "" {
				if m.HasHTML && !a.JSON && !a.Quiet {
					fmt.Fprintln(a.Out, "\nHTML only: `--raw` prints the source; the panel shows it rendered.")
				}
				return nil
			}
			a.bodies(nil, m.Text)
			return nil
		},
	}
	show.Flags().BoolVar(&raw, "raw", false, "print the message's source (message/rfc822)")
	var yes bool
	clear := &cobra.Command{
		Use:   "clear",
		Short: "Empty the sandbox (a test suite does it before a run)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !yes {
				ok, err := a.confirm("Empty the sandbox? [y/N] ", "--yes")
				if err != nil || !ok {
					return err
				}
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/email/sandbox/messages", nil, nil, nil); err != nil {
				return err
			}
			return a.print(map[string]bool{"cleared": true}, func(w *tabwriter.Writer) { fmt.Fprintln(w, "The sandbox is empty.") })
		},
	}
	clear.Flags().BoolVar(&yes, "yes", false, "do not ask")
	cmd.AddCommand(show, clear)
	return cmd
}

// bodies prints a message's HTML and text after its details, in a table's
// place only: never with -o json|yaml or -q.
func (a *App) bodies(html, text *string) {
	if a.JSON || a.Quiet {
		return
	}
	if html != nil && *html != "" {
		fmt.Fprintf(a.Out, "\n--- HTML\n%s\n", *html)
	}
	if text != nil && *text != "" {
		fmt.Fprintf(a.Out, "\n--- Text\n%s\n", *text)
	}
}
