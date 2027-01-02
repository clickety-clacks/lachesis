package api

type helpTopic struct {
	Topic         string        `json:"topic"`
	Summary       string        `json:"summary"`
	Prerequisites []helpPrereq  `json:"prerequisites"`
	Examples      []helpExample `json:"examples"`
}
type helpPrereq struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}
type helpExample struct {
	Description string `json:"description"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Body        any    `json:"body"`
}

var topics = map[string]helpTopic{
	"usage":      {"usage", "Read normalized and raw usage for registered accounts. Lachesis records normalized observations after the feature is installed, keeps seven days of bounded history, and does not backfill from the cache. The service samples about every 15 minutes while running, and each successful fresh usage read records an observation. Forecast requests use stored history and do not trigger provider reads. The default forecast uses up to 48 hours with a 24-hour comparison and needs at least one hour of observed coverage for a useful burn estimate. Flat intervals at 100 percent are censored demand, so rates use observed uncapped intervals and qualify the unknown demand while capped. Per-account history is available at /api/v1/accounts/{id}/usage/history. Per-account forecasts keep flat, sparse, stale, reset, and reauth states explicit. The aggregate forecast is at /api/v1/usage/forecast and keeps separate pools for each provider, known plan, window ID, and duration. Pooling assumes switching work between accounts with matching known capacity. Overlapping limits can strand capacity, so pooled runway is optimistic rather than a routing guarantee.", []helpPrereq{{"ACCOUNT_EXISTS", "Register at least one account."}}, []helpExample{{"Read all usage", "GET", "/api/v1/usage?refresh=background", nil}, {"Read account history", "GET", "/api/v1/accounts/{id}/usage/history", nil}, {"Read account forecast", "GET", "/api/v1/accounts/{id}/usage/forecast", nil}, {"Read aggregate forecast", "GET", "/api/v1/usage/forecast", nil}}},
	"accounts":   {"accounts", "List and deregister accounts without deleting credentials.", nil, []helpExample{{"List accounts", "GET", "/api/v1/accounts", nil}}},
	"adopt":      {"adopt", "Verify and register an existing file-backed provider store.", []helpPrereq{{"CREDENTIAL_EXISTS", "The provider CLI credential already exists in a file-backed home."}}, []helpExample{{"Adopt default Codex", "POST", "/api/v1/accounts/adopt", map[string]any{"provider": "codex", "label": "personal", "source": map[string]any{"kind": "default"}}}, {"Adopt a Claude home by replacing <absolute-provider-home> with its absolute path.", "POST", "/api/v1/accounts/adopt", map[string]any{"provider": "claude", "label": "work", "source": map[string]any{"kind": "home", "path": "<absolute-provider-home>"}}}}},
	"onboard":    {"onboard", "Start an isolated login job. Codex uses device authorization: poll the job, open verification_url on any device, enter user_code, then continue polling. Claude keeps its browser-login flow. There is no callback or SSH-forwarding fallback for Codex.", []helpPrereq{{"CLI_AVAILABLE", "Install the provider CLI."}, {"CODEX_DEVICE_AUTHORIZATION_ENABLED", "For Codex, enable device code authentication in ChatGPT security settings or workspace permissions."}}, []helpExample{{"Onboard Codex", "POST", "/api/v1/accounts", map[string]any{"provider": "codex", "label": "personal"}}, {"Onboard Claude", "POST", "/api/v1/accounts", map[string]any{"provider": "claude", "label": "work"}}, {"Read job help", "GET", "/api/v1/help/jobs", nil}}},
	"jobs":       {"jobs", "For Codex, poll until verification_url and user_code are present, open verification_url on any device, enter user_code, then continue polling. Codex has no callback or SSH-forwarding fallback. For Claude, poll until authorization_url is present, open it, then submit the returned code once. Inspect or cancel any login job. JOB_PROCESS_STOP_FAILED and CREDENTIAL_CLEANUP_PENDING retain the active lock; retry cancellation after fixing the reported condition.", nil, []helpExample{{"Inspect job", "GET", "/api/v1/jobs/{id}", nil}, {"Submit a Claude authorization code", "POST", "/api/v1/jobs/{id}/code", map[string]any{"code": "<paste-code>"}}, {"Cancel or retry cleanup", "POST", "/api/v1/jobs/{id}/cancel", nil}}},
	"verify":     {"verify", "Check current credential and usage without inference.", []helpPrereq{{"ACCOUNT_EXISTS", "Use a registered account ID."}}, []helpExample{{"Verify", "POST", "/api/v1/accounts/{id}/verify", nil}}},
	"re-onboard": {"re-onboard", "Replace a known account credential. For Codex, poll until verification_url and user_code are present, open verification_url on any device, enter user_code, then continue polling. Codex has no callback or SSH-forwarding fallback. Claude uses browser login.", []helpPrereq{{"ACCOUNT_EXISTS", "Use a registered account ID."}}, []helpExample{{"Re-onboard", "POST", "/api/v1/accounts/{id}/re-onboard", nil}}},
	"refresh":    {"refresh", "Refresh, commit, and verify a credential.", []helpPrereq{{"CLI_QUIESCENT", "Stop the matching provider CLI."}}, []helpExample{{"Refresh", "POST", "/api/v1/accounts/{id}/refresh", nil}}},
	"health":     {"health", "Inspect service, provider, and account health.", nil, []helpExample{{"Health", "GET", "/api/v1/health", nil}}},
}
