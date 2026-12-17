package nativeui

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// commandHint is a command that may fix a failed connection.
type commandHint struct {
	label, command string
	copyOnly       bool // it has parts to fill in first
}

// connectionHelp is what a failed connection's screen says, as the web UI's
// ConnectionErrorView does.
type connectionHelp struct {
	title string
	hints []string
	// fix usually settles it on its own; fallback is for when it does not.
	fix, fallback *commandHint
	// diagnostic is set when fix only looks, so running it is no sign-in.
	diagnostic bool
}

// What is typed into a terminal is read by its line discipline before any
// shell sees quotes, and a context's name often comes from someone else. So
// names outside these sets are not escaped: their command is not offered.
var (
	shellSafe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]*$`)
	shellSafePath = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]*$`)
	gcpZone       = regexp.MustCompile(`^[a-z]+-[a-z]+\d+-[a-z]$`)
)

func profileFlag(profile string) string {
	if !shellSafePath.MatchString(profile) {
		return ""
	}
	return " --profile " + profile
}

const ifNotWorking = "If that doesn't work, refresh cluster credentials:"

func gkeCredentials(n contextName) *commandHint {
	if !shellSafe.MatchString(n.cluster) || !shellSafe.MatchString(n.region) || !shellSafe.MatchString(n.account) {
		return nil
	}
	flag := cond(gcpZone.MatchString(n.region), "--zone", "--region")
	return &commandHint{label: ifNotWorking, command: fmt.Sprintf("gcloud container clusters get-credentials %s %s %s --project %s", n.cluster, flag, n.region, n.account)}
}

func eksCredentials(n contextName, profile string) *commandHint {
	if !shellSafe.MatchString(n.cluster) || !shellSafe.MatchString(n.region) {
		return nil
	}
	return &commandHint{label: ifNotWorking, command: fmt.Sprintf("aws eks update-kubeconfig --name %s --region %s%s", n.cluster, n.region, profileFlag(profile))}
}

func aksCredentials() *commandHint {
	return &commandHint{label: ifNotWorking, command: "az aks get-credentials --name <cluster> --resource-group <rg>", copyOnly: true}
}

func gcloudLogin(label string) *commandHint {
	return &commandHint{label: label, command: "gcloud auth login"}
}

func azLogin(label string) *commandHint { return &commandHint{label: label, command: "az login"} }

// kubectlCheck runs the same credential command and prints its real error,
// and a browser sign-in can finish there. The credential command itself is
// never offered: it prints a live access token.
func kubectlCheck(context string, runnable bool) *commandHint {
	if !shellSafePath.MatchString(context) {
		return nil
	}
	return &commandHint{label: "Run this to see the sign-in error and finish signing in:", command: "kubectl --context " + context + " version", copyOnly: !runnable}
}

// helpFor is the help for one class of error. recovers is whether Radar keeps
// checking by itself; runnable whether a terminal would open on this context.
func helpFor(errType, context, profile string, recovers, runnable bool) connectionHelp {
	n := parseContextName(context)
	switch errType {
	case "auth":
		return signInHelp(n, context, profile, runnable)
	case "auth-rejected":
		return rejectedHelp(n, profile)
	case "auth-plugin-stuck":
		return connectionHelp{
			title: "Credential Plugin Stopped Responding",
			hints: []string{
				"The credential command configured by this kubeconfig did not return before the deadline.",
				"Check that your cloud-provider CLI and its identity-provider or network dependencies are responsive.",
				cond(recovers, "Radar will keep checking in the background and reconnect when the credential command recovers.",
					"Once the credential command responds, use Retry Connection."),
			},
			fix: kubectlCheck(context, runnable),
		}
	case "timeout":
		return timeoutHelp(n, profile)
	case "config":
		return connectionHelp{title: "Kubeconfig Problem", hints: []string{
			"Radar could not load a usable kubeconfig for this context",
			"If the file exists, check the local Radar logs for the exact parse or load failure",
			"If no kubeconfig is configured, Radar checks ~/.kube/config; set KUBECONFIG or pass --kubeconfig <path> for another location",
		}}
	case "rbac":
		return connectionHelp{title: "Insufficient Permissions", hints: []string{
			"Your user account can connect but lacks required RBAC permissions",
			"Ask your cluster admin for a ClusterRole with list/watch access",
			"For read-only access, the built-in \"view\" ClusterRole is usually sufficient",
			"You can also try: kubectl auth can-i --list",
		}}
	case "network":
		return connectionHelp{title: "Network Unreachable", hints: []string{
			"The cluster may be unreachable from your network",
			"Check if VPN connection is required",
			"Verify firewall rules allow access",
			"Confirm the cluster is running",
		}}
	case "tls":
		return connectionHelp{title: "Certificate Error", hints: []string{
			"Radar reached the Kubernetes API, but the TLS handshake failed",
			"If the error mentions \"bad certificate\" or \"certificate required\", the cluster rejected Radar's client certificate — it may have expired (kubeadm certs expire after a year). Renew it (e.g. kubeadm certs renew) or re-download the kubeconfig",
			"Otherwise check the kubeconfig cluster server hostname and certificate-authority settings",
			"If this cluster intentionally uses a private CA, refresh the kubeconfig for this context",
		}}
	}
	return connectionHelp{title: "Connection Failed", hints: []string{
		"Check your kubeconfig is valid",
		"Verify the cluster endpoint is correct",
		"Try switching to a different context",
	}}
}

func signInHelp(n contextName, context, profile string, runnable bool) connectionHelp {
	switch n.provider {
	case "GKE":
		return connectionHelp{title: "GKE Authentication Failed",
			hints: []string{"Radar could not get Google Cloud credentials for this context."},
			fix:   gcloudLogin("Refresh Google Cloud credentials:"), fallback: gkeCredentials(n)}
	case "EKS":
		return connectionHelp{title: "EKS Authentication Failed",
			hints: []string{
				"Radar could not get AWS credentials for this context.",
				"For AWS SSO contexts, the SSO session may need login.",
			},
			fix:      &commandHint{label: "If this context uses AWS SSO, refresh credentials:", command: "aws sso login" + profileFlag(profile)},
			fallback: eksCredentials(n, profile)}
	case "AKS":
		return connectionHelp{title: "AKS Authentication Failed",
			hints: []string{"Radar could not get Azure credentials for this context."},
			fix:   azLogin("Refresh Azure credentials:"), fallback: aksCredentials()}
	}
	return connectionHelp{title: "Authentication Failed",
		hints: []string{
			"Radar could not get Kubernetes credentials for this context",
			"Sign in again the way you usually do for this cluster, then use Retry Connection",
		},
		fix: kubectlCheck(context, runnable)}
}

func rejectedHelp(n contextName, profile string) connectionHelp {
	switch n.provider {
	case "EKS":
		flag := profileFlag(profile)
		h := connectionHelp{title: "EKS Could Not Authenticate This Request",
			hints: []string{
				"EKS returned HTTP 401, so Kubernetes could not authenticate this request.",
				"The AWS credential may be missing, stale, or revoked, or its IAM principal may not be mapped through an EKS access entry or the cluster's legacy aws-auth configuration.",
				"If the credential is current, ask a cluster admin to verify the mapping for the IAM principal used by this context.",
				cond(flag != "", "The commands below use the AWS profile pinned by this context's kubeconfig exec block. If it also pins --role-arn, inspect that role instead.",
					"The diagnostic uses the terminal's current AWS profile. If the kubeconfig exec block pins AWS_PROFILE or --role-arn, use that profile or role instead."),
				"API and API_AND_CONFIG_MAP modes use access entries; CONFIG_MAP mode uses the aws-auth ConfigMap.",
			},
			fallback: &commandHint{
				label:   cond(flag != "", "If this profile uses AWS SSO, re-login and retry:", "If this context uses the current AWS SSO profile, re-login and retry:"),
				command: "aws sso login" + flag,
			}}
		if shellSafe.MatchString(n.cluster) && shellSafe.MatchString(n.region) {
			h.diagnostic = true
			h.fix = &commandHint{
				label: cond(flag != "", "Inspect the caller and authentication mode for the pinned AWS profile:", "Inspect the caller and authentication mode for the current terminal AWS profile:"),
				command: fmt.Sprintf("aws sts get-caller-identity%s && aws eks describe-cluster --name %s --region %s%s --query cluster.accessConfig.authenticationMode --output text",
					flag, n.cluster, n.region, flag),
			}
		}
		return h
	case "GKE":
		return connectionHelp{title: "GKE Could Not Authenticate This Request",
			hints: []string{
				"GKE returned HTTP 401, so Kubernetes could not authenticate this request.",
				"The credential or auth plugin may be missing or misconfigured, or the OAuth token may be stale or revoked.",
			},
			fix: gcloudLogin("Refresh Google Cloud credentials:"), fallback: gkeCredentials(n)}
	case "AKS":
		return connectionHelp{title: "AKS Could Not Authenticate This Request",
			hints: []string{
				"AKS returned HTTP 401, so Kubernetes could not authenticate this request.",
				"The credential may be missing, stale, or revoked — re-authenticating usually resolves this.",
			},
			fix: azLogin("Refresh Azure credentials:"), fallback: aksCredentials()}
	}
	return connectionHelp{title: "Kubernetes Could Not Authenticate This Request", hints: []string{
		"The Kubernetes API returned HTTP 401, so it could not authenticate this request.",
		"The kubeconfig user may not have supplied a credential, or its credential may be expired or revoked.",
		"If the cluster maps identities explicitly, the principal used by this context may not be mapped yet.",
	}}
}

func timeoutHelp(n contextName, profile string) connectionHelp {
	h := connectionHelp{title: "Connection Timed Out", hints: []string{
		"The Kubernetes API did not respond before the deadline.",
		"Check VPN, firewall rules, and whether the cluster endpoint is reachable.",
	}}
	switch n.provider {
	case "GKE":
		h.hints = append(h.hints, "If the endpoint is reachable, Google Cloud credentials may need refresh.")
		h.fix, h.fallback = gcloudLogin("If network access looks healthy, refresh Google Cloud credentials:"), gkeCredentials(n)
	case "EKS":
		h.hints = append(h.hints, "If the endpoint is reachable, AWS credentials or SSO may need refresh.")
		h.fix = &commandHint{label: "If this context uses AWS SSO and network access looks healthy, refresh credentials:", command: "aws sso login" + profileFlag(profile)}
		h.fallback = eksCredentials(n, profile)
	case "AKS":
		h.hints = append(h.hints, "If the endpoint is reachable, Azure credentials may need refresh.")
		h.fix, h.fallback = azLogin("If network access looks healthy, refresh Azure credentials:"), aksCredentials()
	default:
		h.hints = []string{
			"The cluster is taking too long to respond",
			"The cluster may be under heavy load",
			"Network latency may be too high",
			"Try again or check cluster health",
		}
	}
	return h
}

func isAuthError(errType string) bool {
	return errType == "auth" || errType == "auth-rejected" || errType == "auth-plugin-stuck"
}

// outageSince is "14:02" for an outage that began today and "Oct 29, 14:02"
// for an older one.
func outageSince(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	t, now = t.Local(), now.Local()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2, 15:04")
}

// elapsedText is "1h 5m", "2m 10s" or "45s".
func elapsedText(d time.Duration) string {
	s := int(max(d, 0).Seconds())
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %dh", s/86400, s/3600%24)
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, s/60%60)
	case s >= 60:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}

// listNames is "a", "a and b" or "a, b and c", and counts what is past three.
func listNames(names []string, more string) string {
	const shown = 3
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	case n <= shown:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	default:
		return strings.Join(names[:shown], ", ") + " and " + plural(n-shown, "more "+more, "more "+more+"s")
	}
}
