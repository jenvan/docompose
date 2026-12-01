package store

import "time"

type AdminUser struct {
	ID            int64      `json:"id"`
	Username      string     `json:"username"`
	PasswordHash  string     `json:"-"`
	TOTPSecretEnc string     `json:"-"`
	TOTPEnabled   bool       `json:"totp_enabled"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastLoginAt   *time.Time `json:"last_login_at,omitempty"`
}

type AdminSession struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	TokenHash  string     `json:"-"`
	CSRFSecret string     `json:"-"`
	IP         string     `json:"ip"`
	UserAgent  string     `json:"user_agent"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Username   string     `json:"username,omitempty"`
}

type APIToken struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Role        string     `json:"role"`
	StackScope  string     `json:"stack_scope"`
	TokenHash   string     `json:"-"`
	TokenPrefix string     `json:"token_prefix"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	PausedAt    *time.Time `json:"paused_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type BasicAuthUser struct {
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash,omitempty"`
}

type SiteOptions struct {
	TLSMode               string            `json:"tls_mode"`
	HTTPRedirect          bool              `json:"http_redirect"`
	HSTS                  bool              `json:"hsts"`
	WWWRedirect           bool              `json:"www_redirect"`
	Streaming             bool              `json:"streaming"`
	ConnectTimeout        string            `json:"connect_timeout"`
	ResponseHeaderTimeout string            `json:"response_header_timeout"`
	MaxBodyBytes          int64             `json:"max_body_bytes"`
	Compression           string            `json:"compression"`
	SecurityHeaders       bool              `json:"security_headers"`
	AccessLog             bool              `json:"access_log"`
	Upstreams             []string          `json:"upstreams,omitempty"`
	LoadBalance           string            `json:"load_balance,omitempty"`
	BasicAuth             []BasicAuthUser   `json:"basic_auth,omitempty"`
	IPAllow               []string          `json:"ip_allow,omitempty"`
	IPDeny                []string          `json:"ip_deny,omitempty"`
	RequestHeaders        map[string]string `json:"request_headers,omitempty"`
	ResponseHeaders       map[string]string `json:"response_headers,omitempty"`
	ForwardAuth           string            `json:"forward_auth,omitempty"`
}

func DefaultSiteOptions() SiteOptions {
	return SiteOptions{TLSMode: "auto", HTTPRedirect: true, Streaming: true, Compression: "none", LoadBalance: "round_robin"}
}

type Site struct {
	ID            int64        `json:"id"`
	Name          string       `json:"name"`
	Kind          string       `json:"kind"`
	UpstreamType  string       `json:"upstream_type"`
	Upstream      string       `json:"upstream"`
	StackID       *int64       `json:"stack_id,omitempty"`
	ServiceName   string       `json:"service_name,omitempty"`
	ServicePort   int          `json:"service_port,omitempty"`
	Options       string       `json:"-"`
	OptionsData   SiteOptions  `json:"options"`
	Enabled       bool         `json:"enabled"`
	SortOrder     int          `json:"sort_order"`
	LastPushAt    *time.Time   `json:"last_push_at,omitempty"`
	LastPushError string       `json:"last_push_error"`
	LastCertEvent string       `json:"last_cert_event"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
	Domains       []SiteDomain `json:"domains"`
}

type SiteDomain struct {
	ID        int64     `json:"id"`
	SiteID    int64     `json:"site_id"`
	Domain    string    `json:"domain"`
	IsPrimary bool      `json:"is_primary"`
	CreatedAt time.Time `json:"created_at"`
}

type Certificate struct {
	ID                    int64      `json:"id"`
	Name                  string     `json:"name"`
	Fingerprint           string     `json:"fingerprint"`
	SANs                  string     `json:"sans"`
	Issuer                string     `json:"issuer"`
	NotBefore             time.Time  `json:"not_before"`
	NotAfter              time.Time  `json:"not_after"`
	Source                string     `json:"source"`
	CurrentVersion        int        `json:"current_version"`
	LastNotifiedThreshold *int       `json:"last_notified_threshold,omitempty"`
	LastNotifiedAt        *time.Time `json:"last_notified_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type Stack struct {
	ID                   int64     `json:"id"`
	Name                 string    `json:"name"`
	Path                 string    `json:"path"`
	Status               string    `json:"status"`
	Source               string    `json:"source"`
	AutoRollback         bool      `json:"auto_rollback"`
	DeployTimeoutSeconds int       `json:"deploy_timeout_seconds"`
	SortOrder            int       `json:"sort_order"`
	ServiceCount         int       `json:"service_count,omitempty"`
	Images               []string  `json:"images,omitempty"`
	Dirty                bool      `json:"dirty"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type StackRevision struct {
	ID              int64     `json:"id"`
	StackID         int64     `json:"stack_id"`
	ComposeChecksum string    `json:"compose_checksum"`
	EnvChecksum     string    `json:"env_checksum"`
	SnapshotRef     string    `json:"snapshot_ref"`
	Reason          string    `json:"reason"`
	CreatedAt       time.Time `json:"created_at"`
}

type Deployment struct {
	ID              int64      `json:"id"`
	StackID         int64      `json:"stack_id"`
	RevisionID      *int64     `json:"revision_id,omitempty"`
	RollbackOf      *int64     `json:"rollback_of,omitempty"`
	TriggerType     string     `json:"trigger_type"`
	TriggeredBy     string     `json:"triggered_by"`
	Status          string     `json:"status"`
	Stage           string     `json:"stage"`
	CancelRequested bool       `json:"cancel_requested"`
	ImageDigests    string     `json:"image_digests"`
	Error           string     `json:"error"`
	Note            string     `json:"note"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
}

type AlertWebhookConfig struct {
	ID              int64     `json:"-"`
	URL             string    `json:"url"`
	HeadersEnc      string    `json:"-"`
	HMACSecretEnc   string    `json:"-"`
	TimeoutMS       int       `json:"timeout_ms"`
	CooldownSeconds int       `json:"cooldown_seconds"`
	Enabled         bool      `json:"enabled"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type DashboardCounts struct {
	StacksTotal      int `json:"stacks_total"`
	StacksRunning    int `json:"stacks_running"`
	StacksUnhealthy  int `json:"stacks_unhealthy"`
	SitesTotal       int `json:"sites_total"`
	SitesEnabled     int `json:"sites_enabled"`
	Certificates     int `json:"certificates_total"`
	CertsExpiring    int `json:"certificates_expiring"`
	CertsExpired     int `json:"certificates_expired"`
	DeploymentsToday int `json:"deployments_today"`
	DeploymentsFail  int `json:"deployments_failed_today"`
}

type AuditLog struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Actor     string    `json:"actor"`
	ViaToken  bool      `json:"via_token"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Result    string    `json:"result"`
	IP        string    `json:"ip"`
	RequestID string    `json:"request_id"`
	Details   string    `json:"details"`
}
