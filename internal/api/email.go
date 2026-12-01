package api

// E-mail sending, as /v1/email/* answers it: sending domains and their DNS
// records, sending keys, the message log, suppressions, templates, webhooks,
// the sandbox and the account's sending health.

type EmailDiagnostic struct {
	Code     string                 `json:"code"`
	Severity string                 `json:"severity"`
	Message  string                 `json:"message"`
	Params   map[string]interface{} `json:"params"`
}

// EmailRecordPresented is a record as the customer's DNS panel wants it typed.
type EmailRecordPresented struct {
	Name  string `json:"name"`
	FQDN  string `json:"fqdn"`
	Value string `json:"value"`
}

type EmailDomainRecord struct {
	Key         string                `json:"key"`
	Purpose     string                `json:"purpose"`
	Type        string                `json:"type"`
	Name        string                `json:"name"`
	Value       string                `json:"value"`
	Required    bool                  `json:"required"`
	State       string                `json:"state"`
	Seen        []string              `json:"seen"`
	Presented   *EmailRecordPresented `json:"presented"`
	Diagnostics []EmailDiagnostic     `json:"diagnostics"`
}

// EmailDNSProvider is who answers for a domain's zone: `platform` is our own
// DNS, where the records are published in one go.
type EmailDNSProvider struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Automation  *string `json:"automation"`
	ProxySwitch bool    `json:"proxy_switch"`
}

type EmailDomain struct {
	ID                string              `json:"id"`
	Domain            string              `json:"domain"`
	DisplayDomain     string              `json:"display_domain"`
	Status            string              `json:"status"`
	Verdict           string              `json:"verdict"`
	TrackingEnabled   bool                `json:"tracking_enabled"`
	TrackingHostState string              `json:"tracking_host_state"`
	TrackOpens        bool                `json:"track_opens"`
	TrackClicks       bool                `json:"track_clicks"`
	Zone              *string             `json:"zone"`
	DNSProvider       *EmailDNSProvider   `json:"dns_provider"`
	Records           []EmailDomainRecord `json:"records"`
	ZoneDiagnostics   []EmailDiagnostic   `json:"zone_diagnostics"`
	VerifiedAt        *string             `json:"verified_at"`
	LastCheckedAt     *string             `json:"last_checked_at"`
	NextCheckAt       string              `json:"next_check_at"`
	CreatedAt         string              `json:"created_at"`
}

type EmailAutoSetupRecord struct {
	Key     string `json:"key"`
	Outcome string `json:"outcome"`
}

type EmailAutoSetup struct {
	Domain  EmailDomain            `json:"domain"`
	Records []EmailAutoSetupRecord `json:"records"`
}

type EmailKeyDomain struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
}

type EmailKeyApp struct {
	ServiceID   string  `json:"service_id"`
	ServiceName *string `json:"service_name"`
	ProjectName *string `json:"project_name"`
}

type EmailKey struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Mode       string           `json:"mode"`
	Access     string           `json:"access"`
	KeyPrefix  string           `json:"key_prefix"`
	Domains    []EmailKeyDomain `json:"domains"`
	CreatedAt  string           `json:"created_at"`
	ExpiresAt  *string          `json:"expires_at"`
	Expired    bool             `json:"expired"`
	LastUsedAt *string          `json:"last_used_at"`
	App        *EmailKeyApp     `json:"app"`
}

// NewEmailKey carries the key itself: the only answer that ever does.
type NewEmailKey struct {
	Key    EmailKey `json:"key"`
	Secret string   `json:"secret"`
}

type EmailSMTPPort struct {
	Port     int    `json:"port"`
	Security string `json:"security"`
}

type EmailConnection struct {
	SendingAvailable bool `json:"sending_available"`
	SMTP             *struct {
		Host     string          `json:"host"`
		Ports    []EmailSMTPPort `json:"ports"`
		Username string          `json:"username"`
	} `json:"smtp"`
	API *struct {
		BaseURL string `json:"base_url"`
	} `json:"api"`
}

type EmailThreshold struct {
	Alert    float64 `json:"alert"`
	Restrict float64 `json:"restrict"`
	Pause    float64 `json:"pause"`
}

type EmailHealth struct {
	Tier        string  `json:"tier"`
	Status      string  `json:"status"`
	Reason      *string `json:"reason"`
	StatusSince *string `json:"status_since"`
	Limits      struct {
		PerSecond int `json:"per_second"`
		PerDay    int `json:"per_day"`
		PerMonth  int `json:"per_month"`
	} `json:"limits"`
	Usage struct {
		Today int `json:"today"`
		Month int `json:"month"`
	} `json:"usage"`
	Rates struct {
		HardBounce *float64 `json:"hard_bounce"`
		Complaint  *float64 `json:"complaint"`
		Block      *float64 `json:"block"`
		SampleDay  int      `json:"sample_day"`
		SampleHour int      `json:"sample_hour"`
	} `json:"rates"`
	Thresholds struct {
		HardBounce EmailThreshold `json:"hard_bounce"`
		Complaint  EmailThreshold `json:"complaint"`
		Block      EmailThreshold `json:"block"`
	} `json:"thresholds"`
}

type EmailLogRow struct {
	MessageID   string `json:"message_id"`
	Idx         int    `json:"idx"`
	AcceptedAt  string `json:"accepted_at"`
	Recipient   string `json:"recipient"`
	Status      string `json:"status"`
	LastEventAt string `json:"last_event_at"`
	LastDetail  string `json:"last_detail"`
	Subject     string `json:"subject"`
	From        string `json:"from"`
	Via         string `json:"via"`
	Stream      string `json:"stream"`
}

type EmailLogPage struct {
	Rows          []EmailLogRow `json:"rows"`
	NextBefore    *string       `json:"next_before"`
	RetentionDays int           `json:"retention_days"`
}

type EmailLogRecipient struct {
	Idx         int    `json:"idx"`
	Address     string `json:"address"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastEventAt string `json:"last_event_at"`
	LastDetail  string `json:"last_detail"`
}

type EmailLogEvent struct {
	Idx            int     `json:"idx"`
	Type           string  `json:"type"`
	OccurredAt     string  `json:"occurred_at"`
	Code           *int    `json:"code"`
	EnhancedCode   *string `json:"enhanced_code"`
	Response       *string `json:"response"`
	RemoteHost     *string `json:"remote_host"`
	Classification *string `json:"classification"`
	Attempt        *int    `json:"attempt"`
	Reason         *string `json:"reason"`
	Asynchronous   bool    `json:"asynchronous"`
	Hard           bool    `json:"hard"`
	Block          bool    `json:"block"`
	TLS            *string `json:"tls"`
	URL            *string `json:"url"`
	Agent          *string `json:"agent"`
	Machine        bool    `json:"machine"`
}

type EmailLogMessage struct {
	ID              string              `json:"id"`
	AcceptedAt      string              `json:"accepted_at"`
	Via             string              `json:"via"`
	Stream          string              `json:"stream"`
	Subject         string              `json:"subject"`
	From            string              `json:"from"`
	MailFrom        string              `json:"mail_from"`
	MessageIDHeader string              `json:"message_id_header"`
	SizeBytes       int64               `json:"size_bytes"`
	Domain          *string             `json:"domain"`
	Key             *EmailKeyRef        `json:"key"`
	Recipients      []EmailLogRecipient `json:"recipients"`
	Events          []EmailLogEvent     `json:"events"`
}

// EmailKeyRef names the key a message was sent with.
type EmailKeyRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KeyPrefix string `json:"key_prefix"`
}

type EmailSuppression struct {
	Address   string  `json:"address"`
	Reason    string  `json:"reason"`
	MessageID *string `json:"message_id"`
	Detail    *string `json:"detail"`
	CreatedAt string  `json:"created_at"`
	Removable bool    `json:"removable"`
}

type EmailSuppressionPage struct {
	Suppressions []EmailSuppression `json:"suppressions"`
	NextBefore   *string            `json:"next_before"`
}

type EmailSuppressionsAdded struct {
	Added   int `json:"added"`
	Already int `json:"already"`
}

type EmailTemplateVersion struct {
	Version   int    `json:"version"`
	Subject   string `json:"subject"`
	CreatedAt string `json:"created_at"`
}

type EmailTemplate struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Alias          *string                `json:"alias"`
	CurrentVersion int                    `json:"current_version"`
	Subject        string                 `json:"subject"`
	HTML           *string                `json:"html"`
	Text           *string                `json:"text"`
	CreatedAt      string                 `json:"created_at"`
	UpdatedAt      string                 `json:"updated_at"`
	Versions       []EmailTemplateVersion `json:"versions"`
}

type EmailTemplatePreview struct {
	Subject string  `json:"subject"`
	HTML    *string `json:"html"`
	Text    *string `json:"text"`
}

type EmailWebhook struct {
	ID           string   `json:"id"`
	URL          string   `json:"url"`
	Description  *string  `json:"description"`
	Events       []string `json:"events"`
	Enabled      bool     `json:"enabled"`
	SecretPrefix string   `json:"secret_prefix"`
	CreatedAt    string   `json:"created_at"`
}

// NewEmailWebhook carries the signing secret: the only answer that ever does.
type NewEmailWebhook struct {
	EmailWebhook
	Secret string `json:"secret"`
}

type EmailWebhookTest struct {
	OK     bool    `json:"ok"`
	Status *int    `json:"status"`
	Error  *string `json:"error"`
	MS     int     `json:"ms"`
}

type EmailSandboxMessage struct {
	ID               string   `json:"id"`
	ReceivedAt       string   `json:"received_at"`
	Via              string   `json:"via"`
	MailFrom         string   `json:"mail_from"`
	RcptTo           []string `json:"rcpt_to"`
	Subject          string   `json:"subject"`
	From             string   `json:"from"`
	To               string   `json:"to"`
	SizeBytes        int64    `json:"size_bytes"`
	HasHTML          bool     `json:"has_html"`
	AttachmentsCount int      `json:"attachments_count"`
}

type EmailSandboxPage struct {
	Messages   []EmailSandboxMessage `json:"messages"`
	NextBefore *string               `json:"next_before"`
}

type EmailSandboxDetail struct {
	EmailSandboxMessage
	HTML *string `json:"html"`
	Text *string `json:"text"`
}

// EmailStatsCounters are one period's (or one point's) counts.
type EmailStatsCounters struct {
	Sent         int `json:"sent"`
	Delivered    int `json:"delivered"`
	Suppressed   int `json:"suppressed"`
	HardBounces  int `json:"hard_bounces"`
	SoftBounces  int `json:"soft_bounces"`
	Blocks       int `json:"blocks"`
	Complaints   int `json:"complaints"`
	Deferrals    int `json:"deferrals"`
	Expired      int `json:"expired"`
	Opens        int `json:"opens"`
	Clicks       int `json:"clicks"`
	Unsubscribes int `json:"unsubscribes"`
	Rejected     int `json:"rejected"`
}

type EmailStatsPoint struct {
	At string `json:"at"`
	EmailStatsCounters
}

type EmailStatsProvider struct {
	Provider   string `json:"provider"`
	Recipients int    `json:"recipients"`
	Delivered  int    `json:"delivered"`
	Bounced    int    `json:"bounced"`
	Complained int    `json:"complained"`
	Pending    int    `json:"pending"`
	Failed     int    `json:"failed"`
	Suppressed int    `json:"suppressed"`
}

// EmailStats is GET /v1/email/stats.
type EmailStats struct {
	From        string             `json:"from"`
	To          string             `json:"to"`
	Granularity string             `json:"granularity"`
	TimeZone    string             `json:"time_zone"`
	Totals      EmailStatsCounters `json:"totals"`
	Rates       struct {
		Delivered    *float64 `json:"delivered"`
		Bounced      *float64 `json:"bounced"`
		Complained   *float64 `json:"complained"`
		Opened       *float64 `json:"opened"`
		Clicked      *float64 `json:"clicked"`
		Unsubscribed *float64 `json:"unsubscribed"`
	} `json:"rates"`
	Series    []EmailStatsPoint `json:"series"`
	Providers *struct {
		Since string               `json:"since"`
		Rows  []EmailStatsProvider `json:"rows"`
	} `json:"providers"`
}
