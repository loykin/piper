#!/usr/bin/env bash
# Outbound URL rule (docs/playbooks/backend/api-conventions.md
# #calling-user-entered-urls): internal/outbound alone decides whether the
# server may call a URL a user entered, and requests to such a URL go through
# a client from outbound.Policy.Client. This check keeps a second copy of
# that rule from appearing elsewhere.
#
# Checked in non-test .go files (tracked and untracked) outside
# internal/outbound:
#   1. IP classification (IsPrivate, IsLoopback, IsLinkLocalUnicast, …, on
#      net.IP or netip.Addr) — the non-public address block is outbound's.
#   2. Building an HTTP client, transport or dialer (http.Client{},
#      http.Transport{}, http.DefaultClient/DefaultTransport, http.Get/Post/
#      Head/PostForm, a *http.Transport assertion for Clone, net.Dialer{},
#      websocket.Dialer{}) — allowed only in the packages listed below, each
#      calling an admin-configured or internal endpoint, never a user-entered
#      URL.
# Comment lines are ignored. _test.go files and docs are not checked.
set -euo pipefail
cd "$(dirname "$0")/.."

doc="docs/playbooks/backend/api-conventions.md#calling-user-entered-urls"
scope=(-- '*.go' ':!*_test.go' ':!internal/outbound/')

# Packages (exact directories, not their subpackages) that may build an HTTP
# client, transport or dialer, each with the endpoint it calls. Keep it
# minimal; a user-entered URL never belongs here.
client_allowed() {
  case "$1" in
    # Artifact store: the HTTP store and the S3 endpoint from the server's
    # storage: config block (or a system admin's candidate config under
    # POST /system/storage/settings/test).
    internal/storage) return 0 ;;
    # Statistics backends (Elasticsearch, ClickHouse, InfluxDB) from the
    # server's stats: config block.
    internal/statsstore) return 0 ;;
    # Jupyter server API and kernel websocket of a notebook server Piper
    # started.
    internal/notebook/execution/jupyter) return 0 ;;
    # Readiness probe of a process Piper started (process.WaitReady).
    internal/process) return 0 ;;
    # Readiness probe of the TensorBoard process the viewer driver started
    # on a loopback port.
    internal/viewer/driver/tensorboard) return 0 ;;
    # E2E harness calling the Piper server under test.
    examples/frontend-e2e) return 0 ;;
  esac
  return 1
}

# Files where IP classification is not about an outbound destination.
# None today; add "path) return 0 ;;" with its reason.
ipclass_allowed() {
  case "$1" in
    *) return 1 ;;
  esac
}

strip_comments() { grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true; }

status=0

ip_hits=$(git grep --untracked -nE \
  '\.(IsPrivate|IsLoopback|IsLinkLocalUnicast|IsLinkLocalMulticast|IsInterfaceLocalMulticast|IsUnspecified|IsMulticast|IsGlobalUnicast)\(\)' \
  "${scope[@]}" | strip_comments || true)
ip_bad=""
while IFS= read -r hit; do
  [ -n "$hit" ] || continue
  if ! ipclass_allowed "${hit%%:*}"; then
    ip_bad+="$hit"$'\n'
  fi
done <<<"$ip_hits"
if [ -n "$ip_bad" ]; then
  echo "IP address classification outside internal/outbound:" >&2
  printf '%s' "$ip_bad" >&2
  echo "Whether the server may call an address is internal/outbound's rule: check a user-entered URL with outbound.Policy.CheckURL and call it through outbound.Policy.Client. See $doc" >&2
  status=1
fi

client_hits=$(git grep --untracked -nE \
  'http\.(Client|Transport)\{|new\(http\.(Client|Transport)\)|http\.Default(Client|Transport)|http\.(Get|Post|PostForm|Head)\(|\(\*http\.Transport\)|net\.Dialer\{|websocket\.(Dialer\{|DefaultDialer)' \
  "${scope[@]}" | strip_comments || true)
client_bad=""
while IFS= read -r hit; do
  [ -n "$hit" ] || continue
  if ! client_allowed "$(dirname "${hit%%:*}")"; then
    client_bad+="$hit"$'\n'
  fi
done <<<"$client_hits"
if [ -n "$client_bad" ]; then
  echo "HTTP client, transport or dialer built outside the allowed packages:" >&2
  printf '%s' "$client_bad" >&2
  echo "A user-entered URL (webhook, Slack, MLflow, …) must be called through outbound.Policy.Client. An admin-configured or internal endpoint may build its own client only if its package is added to the allow-list in scripts/check-outbound.sh with the endpoint it calls. See $doc" >&2
  status=1
fi

[ "$status" -eq 0 ] || exit 1
echo "outbound check: OK"
