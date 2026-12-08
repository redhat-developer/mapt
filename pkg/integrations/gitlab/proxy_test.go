package gitlab

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestProxyEnv(t *testing.T) {
	env, err := ProxyEnv("http://proxy.example.com:3128", "localhost, .internal.example.com,10.0.0.5,::1,*")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	want := []string{
		"HTTP_PROXY=http://proxy.example.com:3128",
		"http_proxy=http://proxy.example.com:3128",
		"HTTPS_PROXY=http://proxy.example.com:3128",
		"https_proxy=http://proxy.example.com:3128",
		"NO_PROXY=localhost,.internal.example.com,10.0.0.5,::1,*",
		"no_proxy=localhost,.internal.example.com,10.0.0.5,::1,*",
	}
	if !reflect.DeepEqual(env, want) {
		t.Errorf("ProxyEnv =\n%q\nwant\n%q", env, want)
	}
}

func TestProxyEnvWithoutNoProxy(t *testing.T) {
	env, err := ProxyEnv("https://proxy.example.com", "")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	if len(env) != 4 || strings.Contains(strings.Join(env, " "), "NO_PROXY") {
		t.Errorf("ProxyEnv = %q; want only the four proxy variables", env)
	}
}

func TestProxyEnvUnset(t *testing.T) {
	env, err := ProxyEnv("", "")
	if err != nil || env != nil {
		t.Errorf("ProxyEnv(\"\", \"\") = %q, %v; want nil, nil", env, err)
	}
}

func TestProxyEnvErrors(t *testing.T) {
	cases := map[string]struct {
		httpProxy, noProxy, wantErr string
	}{
		"CIDR in no-proxy":        {"http://proxy:3128", "localhost,192.168.0.0/16", "192.168.0.0/16\" is a CIDR range"},
		"IPv6 CIDR in no-proxy":   {"http://proxy:3128", "fd00::/8", "is a CIDR range"},
		"invalid no-proxy entry":  {"http://proxy:3128", "bad host", "is not a host name"},
		"no-proxy without proxy":  {"", "localhost", "needs --glrunner-http-proxy"},
		"proxy without scheme":    {"proxy.example.com:3128", "", "--glrunner-http-proxy"},
		"proxy with bad scheme":   {"ftp://proxy.example.com", "", "must use http or https"},
		"proxy without host":      {"http://:3128", "", "must be a URL"},
		"unescaped # in password": {"http://user:p#ss@proxy:3128", "", "percent-encode"},
		// "user:12" parses as host and port, so the error comes from the fragment check.
		"unescaped # after digits": {"http://user:12#x@proxy:3128", "", "percent-encode"},
		"unescaped ? in password":  {"http://user:p?ss@proxy:3128", "", "percent-encode"},
		"proxy with path":          {"http://proxy:3128/path/", "", "must not have a path"},
		"only separators":          {"http://proxy:3128", " , ,", "has no entries"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ProxyEnv(tc.httpProxy, tc.noProxy)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("ProxyEnv(%q, %q) error = %v; want it to contain %q", tc.httpProxy, tc.noProxy, err, tc.wantErr)
			}
		})
	}
}

func TestProxyEnvErrorsHideThePassword(t *testing.T) {
	for _, proxy := range []string{
		"ftp://user:s3cret@proxy:3128",
		"http://user:s3cret@proxy:3128/path",
		"http://user:s3cret#@proxy:3128",
		// "user:12" parses as host and port, so the rest lands in the fragment or query.
		"http://user:12#s3cret@proxy:3128",
		"http://user:12?s3cret@proxy:3128",
		"ftp://user:12#s3cret@proxy:3128",
	} {
		_, err := ProxyEnv(proxy, "")
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("ProxyEnv(%q) error = %v; want an error without the password", proxy, err)
		}
	}
}

func TestProxyEnvAccepts(t *testing.T) {
	for _, proxy := range []string{
		"http://proxy.example.com:3128/",
		"http://user:p%23ss@proxy.example.com:3128",
		"https://[fd00::1]:3128",
	} {
		if _, err := ProxyEnv(proxy, ""); err != nil {
			t.Errorf("ProxyEnv(%q): %v", proxy, err)
		}
	}
}

func TestNoProxyEntries(t *testing.T) {
	env, err := ProxyEnv("http://proxy:3128", "example.com.,_svc.internal,.corp.example.com.,localhost,LOCALHOST,example.com.")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	want := "NO_PROXY=example.com.,_svc.internal,.corp.example.com.,localhost"
	if env[4] != want {
		t.Errorf("NO_PROXY = %q, want %q", env[4], want)
	}
}

// registerArgs runs the rendered `gitlab-runner register` command with a fake
// gitlab-runner and returns the arguments it received, one per line. Lines that
// start with "ENV " carry the proxy variables the command saw.
func registerArgs(t *testing.T, snippet string) []string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	start := strings.Index(snippet, "sudo gitlab-runner register")
	if start < 0 {
		start = strings.Index(snippet, `sudo env "${_proxy_env[@]}" gitlab-runner register`)
	}
	if start < 0 {
		t.Fatal("snippet has no gitlab-runner register command")
	}
	var lines []string
	for _, line := range strings.Split(snippet[start:], "\n") {
		lines = append(lines, line)
		if !strings.HasSuffix(strings.TrimSpace(line), `\`) {
			break
		}
	}
	dir := t.TempDir()
	fake := "#!/bin/bash\nfor v in " + strings.Join(proxyKeys, " ") +
		"; do printenv \"$v\" >/dev/null && echo \"ENV $v=$(printenv \"$v\")\"; done\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "gitlab-runner"), []byte(fake), 0o700); err != nil {
		t.Fatalf("write fake gitlab-runner: %v", err)
	}
	script := "sudo() { \"$@\"; }\n_docker_dns_args=()\n" + proxyEnvLine(snippet) + strings.Join(lines, "\n") + "\n"
	path := filepath.Join(dir, "register.sh")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	cmd := exec.Command("bash", path)
	cmd.Env = append(cleanEnv(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("register command failed: %v\n%s", err, out)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

var proxyKeys = []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"}

// cleanEnv is the test process environment without proxy variables, so a proxy
// on the machine running the tests does not leak into the scripts.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if key == "PATH" || slices.Contains(proxyKeys, key) {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// proxyEnvLine returns the rendered `_proxy_env=(...)` line, or "" without a proxy.
func proxyEnvLine(snippet string) string {
	for _, line := range strings.Split(snippet, "\n") {
		if strings.HasPrefix(line, "_proxy_env=(") {
			return line + "\n"
		}
	}
	return ""
}

// proxySetup runs the rendered proxy block of the Linux snippet with /etc moved
// under a temporary root and sudo and systemctl stubbed. It returns the root,
// the proxy variables exported to the rest of the script, and the systemctl calls.
func proxySetup(t *testing.T, snippet string) (root string, exported []string, systemctl []string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	start := strings.Index(snippet, "_proxy_env=(")
	end := strings.Index(snippet, "# Download GitLab Runner")
	if start < 0 || end < start {
		t.Fatal("snippet has no proxy setup block")
	}
	// Move the files the block writes, but keep the path it writes into the drop-ins.
	block := strings.ReplaceAll(snippet[start:end], "/etc/", "$ROOT/etc/")
	block = strings.ReplaceAll(block, "EnvironmentFile=$ROOT/etc/", "EnvironmentFile=/etc/")
	root = t.TempDir()
	log := filepath.Join(root, "systemctl.log")
	script := "set -e\nsudo() { \"$@\"; }\nsystemctl() { echo \"$*\" >> \"$LOG\"; }\n" + block +
		"for v in " + strings.Join(proxyKeys, " ") + "; do printenv \"$v\" >/dev/null && echo \"$v=$(printenv \"$v\")\"; done\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(cleanEnv(), "PATH="+os.Getenv("PATH"), "ROOT="+root, "LOG="+log)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("proxy setup failed: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(log)
	return root, strings.Split(strings.TrimSpace(string(out)), "\n"), strings.Split(strings.TrimSpace(string(calls)), "\n")
}

func envArgs(args []string) []string {
	var env []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--env" {
			env = append(env, args[i+1])
		}
	}
	return env
}

func TestSnippetRegistersProxyEnv(t *testing.T) {
	// A proxy password may contain shell characters; they must reach the runner unchanged.
	proxy := `http://user:p'a$s@proxy.example.com:3128`
	env, err := ProxyEnv(proxy, "localhost,.example.com")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}

	for _, platform := range []Platform{Linux, Darwin} {
		t.Run(string(platform), func(t *testing.T) {
			args := newRunnerArgs("", Amd64)
			args.Platform = &platform
			args.Env = env
			got := envArgs(registerArgs(t, renderSnippet(t, args)))
			if !reflect.DeepEqual(got, env) {
				t.Errorf("register --env values =\n%q\nwant\n%q", got, env)
			}
		})
	}
}

func TestSnippetLinuxPowerRegistersProxyEnv(t *testing.T) {
	env, err := ProxyEnv("http://proxy.example.com:3128", "localhost")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	args := newPowerArgs("us-south", testResolvers, 1450)
	args.Env = env
	registered := registerArgs(t, renderSnippet(t, args))
	if got := envArgs(registered); !reflect.DeepEqual(got, env) {
		t.Errorf("register --env values =\n%q\nwant\n%q", got, env)
	}
	if !strings.Contains(strings.Join(registered, "\n"), "--docker-volumes") {
		t.Errorf("the arguments after --env were lost: %q", registered)
	}
}

func TestSnippetWithoutProxyHasNoEnv(t *testing.T) {
	for _, platform := range []Platform{Linux, Darwin, Windows} {
		args := newRunnerArgs("", Amd64)
		args.Platform = &platform
		if snippet := renderSnippet(t, args); strings.Contains(snippet, "--env") {
			t.Errorf("%s snippet without a proxy must not pass --env", platform)
		}
	}
}

func TestSnippetWindowsQuotesProxyEnv(t *testing.T) {
	windows := Windows
	args := newRunnerArgs("", Amd64)
	args.Platform = &windows
	args.Env = []string{"HTTP_PROXY=http://us'er@proxy:3128"}
	snippet := renderSnippet(t, args)
	want := "  --env 'HTTP_PROXY=http://us''er@proxy:3128' `\n  --executor \"shell\""
	if !strings.Contains(snippet, want) {
		t.Errorf("Windows snippet missing %q:\n%s", want, snippet)
	}
}

func TestSnippetLinuxProxySetup(t *testing.T) {
	// Shell and systemd characters in the password must reach every consumer unchanged.
	env, err := ProxyEnv(`http://user:p'a$s%40;x@proxy.example.com:3128`, "localhost,.example.com")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	for _, power := range []bool{false, true} {
		t.Run(map[bool]string{false: "x86", true: "power"}[power], func(t *testing.T) {
			args := newRunnerArgs("", Amd64)
			if power {
				args = newPowerArgs("us-south", testResolvers, 1450)
			}
			args.Env = env
			snippet := renderSnippet(t, args)
			if !strings.Contains(snippet, "set -e\n\n# The host reaches the internet only through the proxy") {
				t.Fatal("the proxy setup must run first, before the runner download")
			}
			root, exported, calls := proxySetup(t, snippet)

			// The download and the other setup steps see the proxy.
			if !reflect.DeepEqual(exported, env) {
				t.Errorf("exported proxy variables =\n%q\nwant\n%q", exported, env)
			}
			// systemd reads one KEY=VALUE per line, and only root can read the file.
			envFile := filepath.Join(root, "etc/gitlab-runner/mapt-proxy.env")
			data, err := os.ReadFile(envFile)
			if err != nil {
				t.Fatalf("read env file: %v", err)
			}
			if got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"); !reflect.DeepEqual(got, env) {
				t.Errorf("env file lines =\n%q\nwant\n%q", got, env)
			}
			if fi, err := os.Stat(envFile); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("env file mode = %v, want 0600 (err %v)", fi.Mode().Perm(), err)
			}
			for _, unit := range []string{"gitlab-runner", "podman"} {
				dropIn, err := os.ReadFile(filepath.Join(root, "etc/systemd/system", unit+".service.d", "mapt-proxy.conf"))
				if err != nil {
					t.Fatalf("read %s drop-in: %v", unit, err)
				}
				want := "[Service]\nEnvironmentFile=/etc/gitlab-runner/mapt-proxy.env\n"
				if string(dropIn) != want {
					t.Errorf("%s drop-in = %q, want %q", unit, dropIn, want)
				}
			}
			// The drop-ins are loaded, and a Podman service that is already running picks them up.
			if want := []string{"daemon-reload", "try-restart podman.service"}; !reflect.DeepEqual(calls, want) {
				t.Errorf("systemctl calls = %q, want %q", calls, want)
			}
		})
	}
}

func TestSnippetLinuxRegisterUsesProxy(t *testing.T) {
	// sudo drops the caller's environment, so register gets the proxy explicitly.
	env, err := ProxyEnv(`http://user:p'a$s@proxy.example.com:3128`, "localhost")
	if err != nil {
		t.Fatalf("ProxyEnv: %v", err)
	}
	args := newRunnerArgs("", Amd64)
	args.Env = env
	var seen []string
	for _, line := range registerArgs(t, renderSnippet(t, args)) {
		if v, ok := strings.CutPrefix(line, "ENV "); ok {
			seen = append(seen, v)
		}
	}
	if !reflect.DeepEqual(seen, env) {
		t.Errorf("register saw proxy variables =\n%q\nwant\n%q", seen, env)
	}
}

func TestSnippetLinuxWithoutProxyHasNoProxySetup(t *testing.T) {
	snippet := renderSnippet(t, newRunnerArgs("", Amd64))
	for _, s := range []string{"_proxy_env", "mapt-proxy", "sudo env"} {
		if strings.Contains(snippet, s) {
			t.Errorf("snippet without a proxy contains %q", s)
		}
	}
}

func TestProxyVars(t *testing.T) {
	env := []string{"HTTP_PROXY=a", "FOO=b", "no_proxy=c", "HTTP_PROXY_X=d", "https_proxy=e"}
	want := []string{"HTTP_PROXY=a", "no_proxy=c", "https_proxy=e"}
	if got := proxyVars(env); !reflect.DeepEqual(got, want) {
		t.Errorf("proxyVars = %q, want %q", got, want)
	}
}

func TestProxyEnvFitsSystemdEnvironmentFile(t *testing.T) {
	// systemd reads EnvironmentFile values literally unless they hold whitespace or a
	// backslash, or start with a quote. Validation must keep those out.
	for _, proxy := range []string{
		`http://u:p\w@proxy:3128`,
		`http://u:p w@proxy:3128`,
		"http://u:p\nw@proxy:3128",
		"http://u:p\tw@proxy:3128",
		`"http://proxy:3128"`,
		`'http://proxy:3128'`,
		`http://pro\xy:3128`,
	} {
		if _, err := ProxyEnv(proxy, ""); err == nil {
			t.Errorf("ProxyEnv(%q) was accepted", proxy)
		}
	}
}
