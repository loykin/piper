package security

// Piper's session cookies. Together with the "Authorization" header they are
// the only request headers Piper reads credentials from (internal/auth: Provider
// sets and reads them); Piper accepts no token in a query parameter.
// internal/tunnelproxy.StripPiperCredentials removes them before a request is
// forwarded to a workload or a Member. They live here, not in internal/auth, so
// the execution plane can strip them without depending on the control
// plane's auth package.
const (
	AccessCookie  = "piper_access"
	RefreshCookie = "piper_refresh"
)
