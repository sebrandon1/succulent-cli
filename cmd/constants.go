package cmd

const (
	cmdNameConfig           = "config"
	cmdNameInfo             = "info"
	cmdNameKubeconfig       = "kubeconfig"
	cmdNameProvision        = "provision"
	defaultRemoteUser       = "root"
	defaultRemotePath       = "/root/ocp/auth/kubeconfig"
	defaultDestDir          = "Downloads"
	defaultMaxWaitMinutes   = 60
	defaultPollIntervalSecs = 0
	minPollIntervalSecs     = 5
	ipVersionDual           = "dual"
	ipVersionIPv6           = "ipv6"
	outputJSON              = "json"
	outputTable             = "table"

	// defaultRateLimit is deliberately conservative: the succulent service runs
	// on a small pool of web workers and a burst of parallel requests can take
	// it down. Zero disables pacing.
	defaultRateLimit = 2.0
	// defaultListConcurrency keeps the info fan-out well inside
	// lib.MaxListConcurrency by default.
	defaultListConcurrency = 3
)
