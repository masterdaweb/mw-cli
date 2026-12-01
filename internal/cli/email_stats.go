package cli

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/masterdaweb/mw-cli/internal/api"
	"github.com/spf13/cobra"
)

// providerWords names a mailbox provider as the statistics count it (by the
// recipient's domain).
var providerWords = map[string]string{
	"gmail": "Gmail", "microsoft": "Microsoft (Outlook, Hotmail)", "yahoo": "Yahoo", "apple": "Apple (iCloud)",
	"uol": "UOL and BOL", "terra": "Terra", "zoho": "Zoho", "proton": "Proton", "other": "Others",
}

// localZone is this machine's IANA zone: TZ, then /etc/localtime's target,
// else UTC. Days are counted there, so "today" is the reader's today.
func localZone() string {
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			name := filepath.ToSlash(target[i+len("zoneinfo/"):])
			if _, err := time.LoadLocation(name); err == nil {
				return name
			}
		}
	}
	return "UTC"
}

// statsWindow is the API's window for the last `days` days, whole days in
// the zone, today included; one day goes by the hour.
func statsWindow(days int, loc *time.Location, now time.Time) (from, to time.Time, granularity string) {
	if days <= 1 {
		return now.Add(-24 * time.Hour).Truncate(time.Hour), now, "hour"
	}
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day()-(days-1), 0, 0, 0, 0, loc)
	return start, now, "day"
}

func emailStatsCmd(a *App) *cobra.Command {
	var days int
	var tz string
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Sending statistics: delivery, bounces, complaints, opens and clicks, by day and by mailbox provider",
		Example: "  mw email stats\n  mw email stats --days 30 --tz America/Sao_Paulo\n" +
			"  mw email stats --days 1            (the last 24 hours, by the hour)",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if days < 1 || days > 90 {
				return fmt.Errorf("--days is 1 to 90")
			}
			zone := firstNonEmpty(tz, localZone())
			loc, err := time.LoadLocation(zone)
			if err != nil {
				return fmt.Errorf("--tz %q is not a time zone (IANA, like America/Sao_Paulo)", zone)
			}
			from, to, granularity := statsWindow(days, loc, time.Now())
			c, err := a.Client()
			if err != nil {
				return err
			}
			q := url.Values{}
			q.Set("from", from.UTC().Format(time.RFC3339))
			q.Set("to", to.UTC().Format(time.RFC3339))
			q.Set("granularity", granularity)
			q.Set("time_zone", zone)
			var s api.EmailStats
			if err := c.Do(cmd.Context(), "GET", "/email/stats", q, nil, &s); err != nil {
				return err
			}
			return a.print(s, func(w *tabwriter.Writer) {
				t := s.Totals
				bounced := t.HardBounces + t.SoftBounces + t.Blocks
				fmt.Fprintf(w, "Period\t%s to %s (%s)\n", when(s.From), when(s.To), s.TimeZone)
				fmt.Fprintf(w, "Sent\t%s\n", thousands(t.Sent))
				fmt.Fprintf(w, "Delivered\t%s (%s of sent)\n", thousands(t.Delivered), ratePct(s.Rates.Delivered))
				fmt.Fprintf(w, "Bounced\t%s (%s of sent: %s hard, %s soft, %s blocked)\n", thousands(bounced), ratePct(s.Rates.Bounced),
					thousands(t.HardBounces), thousands(t.SoftBounces), thousands(t.Blocks))
				fmt.Fprintf(w, "Complaints\t%s (%s of delivered)\n", thousands(t.Complaints), ratePct(s.Rates.Complained))
				fmt.Fprintf(w, "Opens\t%s (%s of delivered, first opens with tracking on)\n", thousands(t.Opens), ratePct(s.Rates.Opened))
				fmt.Fprintf(w, "Clicks\t%s (%s of delivered)\n", thousands(t.Clicks), ratePct(s.Rates.Clicked))
				fmt.Fprintf(w, "Not sent\t%s suppressed, %s refused for their content\n", thousands(t.Suppressed), thousands(t.Rejected))
				fmt.Fprintln(w)
				layout := "2006-01-02"
				if s.Granularity == "hour" {
					layout = "2006-01-02 15:00"
				}
				fmt.Fprintln(w, strings.ToUpper(s.Granularity)+"\tSENT\tDELIVERED\tBOUNCED\tCOMPLAINTS\tOPENS\tCLICKS")
				for _, p := range s.Series {
					at, err := time.Parse(time.RFC3339Nano, p.At)
					label := p.At
					if err == nil {
						label = at.In(loc).Format(layout)
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", label, thousands(p.Sent), thousands(p.Delivered),
						thousands(p.HardBounces+p.SoftBounces+p.Blocks), thousands(p.Complaints), thousands(p.Opens), thousands(p.Clicks))
				}
				fmt.Fprintln(w)
				if s.Providers == nil {
					fmt.Fprintln(w, "By provider\tthe period starts before what the plan keeps in the message log")
					return
				}
				fmt.Fprintf(w, "PROVIDER (since %s)\tRECIPIENTS\tDELIVERED\tBOUNCED\tCOMPLAINTS\tQUEUED\n", when(s.Providers.Since))
				for _, r := range s.Providers.Rows {
					name := providerWords[r.Provider]
					if name == "" {
						name = providerWords["other"]
					}
					delivered, bouncedRate := "—", "—"
					if r.Recipients > 0 {
						delivered = ratePctOf(float64(r.Delivered) / float64(r.Recipients))
						bouncedRate = ratePctOf(float64(r.Bounced) / float64(r.Recipients))
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", name, thousands(r.Recipients), delivered, bouncedRate,
						thousands(r.Complained), thousands(r.Pending))
				}
			})
		},
	}
	cmd.Flags().IntVar(&days, "days", 7, "the last N days, today included (1: the last 24 hours, by the hour)")
	cmd.Flags().StringVar(&tz, "tz", "", "the zone days are counted in (default: this machine's)")
	return cmd
}
