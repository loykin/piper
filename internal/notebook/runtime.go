package notebook

import (
	"fmt"
	"regexp"
)

const ContainerWorkDir = "/home/jovyan/work"

// allowHiddenArg permits the Contents API to create/read dot-prefixed
// files and directories — jupyter_server's FileContentsManager rejects
// them by default (ContentsManager.allow_hidden defaults to False).
// docs/design/jupyter-mcp-execution.md §5.3 puts execution result notebooks at
// .piper/executions/{execution_id}/result.ipynb specifically so they stay
// out of a user's normal JupyterLab file browser view; without this flag
// every write under that path 400s with "Cannot create file or directory"
// — confirmed live against a real jupyter_server (a non-dot-prefixed
// directory at the same nesting depth succeeds with the exact same
// request shape, isolating the cause to the leading dot, not depth or
// permissions).
const allowHiddenArg = "--ContentsManager.allow_hidden=True"

// tokenArg is the start argument that carries the server's token.
const tokenArg = "--ServerApp.token="

// TokensInArgs returns the tokens in a Jupyter server's start arguments, given
// one by one or inside a launch script, so that a driver can redact them from
// the log of a server it finds running.
func TokensInArgs(args []string) []string {
	var tokens []string
	for _, arg := range args {
		for _, match := range tokenInArg.FindAllStringSubmatch(arg, -1) {
			tokens = append(tokens, match[1])
		}
	}
	return tokens
}

var tokenInArg = regexp.MustCompile(regexp.QuoteMeta(tokenArg) + `([^\s'"]+)`)

// JupyterStartArgs returns the canonical notebook server flags for container
// runtimes that use start-notebook.py as the entrypoint command.
// token is the per-start secret Piper's notebook proxy injects; every driver
// passes one, so the Jupyter port is never reachable without it.
func JupyterStartArgs(baseURL, token, rootDir string, port int) []string {
	return []string{
		"start-notebook.py",
		"--ServerApp.base_url=" + baseURL,
		tokenArg + token,
		"--IdentityProvider.token=" + token,
		"--ServerApp.root_dir=" + rootDir,
		"--ServerApp.trust_xheaders=True",
		"--ServerApp.allow_origin=*",
		"--no-browser",
		"--ServerApp.port_retries=0",
		allowHiddenArg,
		fmt.Sprintf("--ServerApp.port=%d", port),
	}
}

// JupyterLabArgs returns the same canonical notebook server flags without the
// container entrypoint command, for direct host-process invocation.
func JupyterLabArgs(baseURL, token, rootDir string, port int) []string {
	return []string{
		"--ServerApp.base_url=" + baseURL,
		tokenArg + token,
		"--IdentityProvider.token=" + token,
		"--ServerApp.root_dir=" + rootDir,
		"--ServerApp.trust_xheaders=True",
		"--ServerApp.allow_origin=*",
		"--no-browser",
		"--ServerApp.port_retries=0",
		allowHiddenArg,
		fmt.Sprintf("--ServerApp.port=%d", port),
	}
}
