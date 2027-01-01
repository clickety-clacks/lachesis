// Check A validates the customer-facing text on an assembled release.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	webURL   = regexp.MustCompile(`https?://[^\s<>"` + "`" + `|\\]+`)
	apiPath  = regexp.MustCompile(`/api/v1\b(?:/(?:[-a-zA-Z0-9_{}.%~]+|<[a-zA-Z0-9_-]+>))*/?(?:\?[-a-zA-Z0-9_.%=&~]+)?`)
	recordID = regexp.MustCompile(`\b(?:wi|asg|art|dr)_[0-9a-fA-F]+`)
	template = regexp.MustCompile(`\{[^}]+\}|<[a-zA-Z0-9_-]+>`)
	link     = regexp.MustCompile(`\]\(<?([^\s)>]+)|^\s*\[[^\]]+\]:\s*<?([^\s>]+)`)
	filePath = regexp.MustCompile(`(?:\.{1,2}/|/|[\w.-]+/)[\w./-]+|\.?\b[\w-]+\.[a-zA-Z][\w.-]*\b`)
	inline   = regexp.MustCompile("`([^`]+)`")
	flagName = regexp.MustCompile(`(?:^|[\s'"` + "`" + `])(-{1,2}[a-zA-Z][a-zA-Z0-9-]*)\b`)
)

type checker struct {
	source    string
	base      string
	allow     map[string]bool
	allowHash map[[sha256.Size]byte]bool
	hosts     hostInventory
	probeFlag func(string) bool
	flags     map[string]bool
	literals  map[string]bool
	assets    map[string]bool
	routes    map[string]string
	helpTopic string
	web       map[string]error
	ctx       context.Context
	client    *http.Client
	failures  int
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Check A:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) (result error) {
	if len(args) < 4 || len(args) > 5 {
		return errors.New("expected source directory, public repository URL, Linux binary, Darwin binary and optional notes")
	}
	source, repoURL, linux, darwin := args[0], args[1], args[2], args[3]
	hosts, err := loadHostInventory(filepath.Join(source, "scripts/check-a-private-hosts.txt"))
	if err != nil {
		return err
	}
	defer func() {
		if result != nil {
			result = errors.New(hosts.redactDiagnostic(result.Error()))
		}
	}()
	c := checker{
		source: source, ctx: ctx, client: &http.Client{}, allow: map[string]bool{}, hosts: hosts,
		allowHash: map[[sha256.Size]byte]bool{},
		flags:     map[string]bool{}, literals: map[string]bool{}, routes: map[string]string{},
		web:    map[string]error{},
		assets: map[string]bool{"lachesis": true, filepath.Base(linux): true, filepath.Base(darwin): true, "SHA256SUMS": false},
	}
	allowlist, err := os.ReadFile(filepath.Join(source, "scripts/check-a-allowlist.txt"))
	if err != nil {
		return err
	}
	for _, passage := range strings.Split(string(allowlist), "\n") {
		if passage == "" {
			continue
		}
		var digest [sha256.Size]byte
		if text, ok := strings.CutPrefix(passage, "sha256:"); ok && len(text) == hex.EncodedLen(len(digest)) {
			if _, err := hex.Decode(digest[:], []byte(text)); err == nil {
				c.allowHash[digest] = true
				continue
			}
		}
		c.allow[passage] = true
	}

	linuxBytes, err := os.ReadFile(linux)
	if err != nil {
		return err
	}
	darwinBytes, err := os.ReadFile(darwin)
	if err != nil {
		return err
	}
	if err := c.checkEmbedded(linuxBytes, darwinBytes); err != nil {
		return err
	}
	if err := c.checkCandidate(linux, args[4:]); err != nil {
		return err
	}
	// Always prove public network access, even for a candidate with no external links.
	c.checkURL("public repository", repoURL, repoURL)
	if err := c.web[repoURL]; err != nil {
		return fmt.Errorf("public repository is unavailable: %w", err)
	}
	if c.failures != 0 {
		return fmt.Errorf("%d unresolved reference(s)", c.failures)
	}
	fmt.Println("Check A passed")
	return nil
}

func (c *checker) allows(passage string, digest [sha256.Size]byte) bool {
	return c.allow[passage] || c.allowHash[digest]
}

func (c *checker) finding(surface, passage, ref string, err error) {
	cleanSurface, cleanPassage, cleanRef := c.hosts.redact(surface), c.hosts.redact(passage), c.hosts.redact(ref)
	if c.allows(passage, sha256.Sum256([]byte(passage))) {
		fmt.Printf("Check A allowed %s: %q in %q\n", cleanSurface, cleanRef, cleanPassage)
		return
	}
	c.failures++
	fmt.Fprintf(os.Stderr, "Check A %s: %q: %s; passage %q\n", cleanSurface, cleanRef, c.hosts.redact(err.Error()), cleanPassage)
}

func references(s string, pattern *regexp.Regexp) []string {
	refs := pattern.FindAllString(s, -1)
	for i, ref := range refs {
		refs[i] = strings.TrimRight(ref, ".,;:!?)]")
	}
	return refs
}

// Go packs neighboring string literals together without terminators. Use the
// tagged literals to delimit product strings and test their presence in each
// executable. This also keeps standard-library URLs out of the comparison.
func (c *checker) checkEmbedded(linux, darwin []byte) error {
	linuxRefs, darwinRefs := map[string]string{}, map[string]string{}
	for _, root := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(c.source, root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			positions := token.NewFileSet()
			file, err := parser.ParseFile(positions, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				lit, ok := node.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil || value == "" {
					return true
				}
				inLinux := bytes.Contains(linux, []byte(value))
				inDarwin := bytes.Contains(darwin, []byte(value))
				if inLinux || inDarwin {
					position := positions.Position(lit.Pos())
					relative := strings.TrimPrefix(path, c.source+string(filepath.Separator))
					c.checkHosts("embedded string", fmt.Sprintf("%s:%d:%d", relative, position.Line, position.Column), value)
				}
				if inLinux && inDarwin {
					c.literals[value] = true
				}
				for _, pattern := range []*regexp.Regexp{webURL, apiPath, recordID} {
					for _, ref := range references(value, pattern) {
						if inLinux {
							linuxRefs[ref] = value
						}
						if inDarwin {
							darwinRefs[ref] = value
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, binary := range []struct {
		name string
		data []byte
		refs map[string]string
	}{
		{"Linux", linux, linuxRefs}, {"Darwin", darwin, darwinRefs},
	} {
		for _, match := range recordID.FindAll(binary.data, -1) {
			if _, found := binary.refs[string(match)]; !found {
				binary.refs[string(match)] = string(match)
			}
		}
		for _, ref := range slices.Sorted(maps.Keys(binary.refs)) {
			if recordID.MatchString(ref) {
				c.finding(binary.name+" binary", binary.refs[ref], ref, errors.New("internal record ID"))
			}
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(linuxRefs)) {
		if _, found := darwinRefs[ref]; !found {
			c.finding("Darwin binary", linuxRefs[ref], ref, errors.New("reference is present only in the Linux binary"))
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(darwinRefs)) {
		if _, found := linuxRefs[ref]; !found {
			c.finding("Linux binary", darwinRefs[ref], ref, errors.New("reference is present only in the Darwin binary"))
		}
	}
	fmt.Printf("Check A inspected embedded references in both binaries (Linux %d, Darwin %d)\n", len(linuxRefs), len(darwinRefs))
	return nil
}

func (c *checker) checkCandidate(binary string, notes []string) error {
	scratch, err := os.MkdirTemp(filepath.Dir(binary), "check-a-")
	if err != nil {
		return err
	}
	for _, dir := range []string{"home", "state", "tmp"} {
		if err := os.Mkdir(filepath.Join(scratch, dir), 0700); err != nil {
			return err
		}
	}
	env := []string{"HOME=" + filepath.Join(scratch, "home"), "TMPDIR=" + filepath.Join(scratch, "tmp"), "PATH="}
	newCommand := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(c.ctx, binary, args...)
		cmd.Dir, cmd.Env = scratch, env
		return cmd
	}

	var startup []string
	for _, args := range [][]string{nil, {"bad-command"}, {"serve", "--bad-flag"}} {
		output, err := newCommand(args...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			return fmt.Errorf("expected a usage error for %q, got %v: %s", args, err, output)
		}
		startup = append(startup, string(output))
	}
	// Probe any documented flags against the actual CLI. A regular file in
	// place of the state directory makes accepted arguments fail before serving.
	if err := os.WriteFile(filepath.Join(scratch, "not-a-directory"), nil, 0600); err != nil {
		return err
	}
	c.probeFlag = func(flag string) bool {
		for _, value := range []string{"0", "true", filepath.Join(scratch, "not-a-directory")} {
			_, err := newCommand("serve", "--state-dir", filepath.Join(scratch, "not-a-directory"), "--"+flag+"="+value).CombinedOutput()
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 1 {
				return true
			}
		}
		return false
	}

	cmd := newCommand("serve", "--state-dir", filepath.Join(scratch, "state"), "--listen-port", "0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		<-exited
	}()

	for c.base == "" {
		address, err := listenerAddress(cmd.Process.Pid)
		if err != nil {
			return err
		}
		if address != "" {
			c.base = "http://" + address
			break
		}
		select {
		case err := <-exited:
			exited <- err
			return fmt.Errorf("candidate exited before listening: %v: %s", err, stderr.String())
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}

	var index struct {
		Topics []struct{ Path string }
	}
	indexBody, err := c.fetchHelp("/api/v1/help")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(indexBody, &index); err != nil {
		return fmt.Errorf("decode help index: %w", err)
	}
	pages := map[string][]byte{"/api/v1/help": indexBody}
	for _, topic := range index.Topics {
		body, err := c.fetchHelp(topic.Path)
		if err != nil {
			return err
		}
		var page struct {
			Examples []struct{ Method, Path string }
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return fmt.Errorf("decode help topic %s: %w", topic.Path, err)
		}
		for _, example := range page.Examples {
			c.routes[example.Path] = example.Method
		}
		pages[topic.Path] = body
		c.helpTopic = strings.TrimPrefix(topic.Path, "/api/v1/help/")
	}
	for _, path := range slices.Sorted(maps.Keys(pages)) {
		if _, err := c.checkJSON(path, pages[path]); err != nil {
			return err
		}
	}
	for i, label := range []string{"no arguments", "bad command", "bad flag"} {
		output := startup[i]
		surface := "startup (" + label + ")"
		hasHost, err := c.checkJSON(surface, []byte(output))
		if err != nil {
			return err
		}
		if !hasHost {
			fmt.Printf("Check A %s: %s", surface, output)
		}
	}
	fmt.Printf("Check A fetched the help index and %d topics\n", len(index.Topics))
	if err := c.checkMarkdown(filepath.Join(c.source, "README.md"), "README.md"); err != nil {
		return err
	}
	for _, path := range notes {
		if err := c.checkMarkdown(path, "release notes"); err != nil {
			return err
		}
	}
	return nil
}

// The Linux TCP table is per network namespace. Match socket inodes from the
// candidate's file descriptors so other loopback services cannot be selected.
func listenerAddress(pid int) (string, error) {
	proc := fmt.Sprintf("/proc/%d", pid)
	fds, err := os.ReadDir(proc + "/fd")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sockets := map[string]bool{}
	for _, fd := range fds {
		name, _ := os.Readlink(filepath.Join(proc, "fd", fd.Name()))
		if inode, ok := strings.CutPrefix(name, "socket:["); ok {
			sockets[strings.TrimSuffix(inode, "]")] = true
		}
	}
	table, err := os.ReadFile(proc + "/net/tcp")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, row := range strings.Split(string(table), "\n") {
		fields := strings.Fields(row)
		if len(fields) < 10 || fields[3] != "0A" || !sockets[fields[9]] {
			continue
		}
		if hexPort, ok := strings.CutPrefix(fields[1], "0100007F:"); ok {
			port, err := strconv.ParseUint(hexPort, 16, 16)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("127.0.0.1:%d", port), nil
		}
	}
	return "", nil
}

func (c *checker) request(method, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	return c.client.Do(req)
}

func (c *checker) fetchHelp(path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/api/v1/help") || apiPath.FindString(path) != path {
		return nil, fmt.Errorf("invalid help path %q", path)
	}
	resp, err := c.request(http.MethodGet, c.base+path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", path, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func (c *checker) checkURL(surface, passage, ref string) {
	u, parseErr := url.Parse(ref)
	if parseErr == nil && u.User == nil && isLoopback(u) && apiPath.FindString(u.RequestURI()) == u.RequestURI() {
		c.checkAPI(surface, passage, u.RequestURI())
		return
	}
	err, checked := c.web[ref]
	if !checked {
		err = c.publicURL(u, parseErr)
		c.web[ref] = err
	}
	if err != nil {
		c.finding(surface, passage, ref, err)
	}
}

func isLoopback(u *url.URL) bool {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (c *checker) publicURL(u *url.URL, err error) error {
	if err != nil || u.User != nil || isLoopback(u) {
		return errors.New("expected a public URL without credentials")
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.User != nil || isLoopback(req.URL) {
			return errors.New("redirect leaves the public web")
		}
		if len(via) >= 10 { // Match net/http's default redirect policy.
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}}
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, requestErr := http.NewRequestWithContext(c.ctx, method, u.String(), nil)
		if requestErr != nil {
			return requestErr
		}
		resp, requestErr := client.Do(req)
		if requestErr != nil {
			err = requestErr
			continue
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			return nil
		}
		err = fmt.Errorf("public URL returned %s", resp.Status)
	}
	return err
}

func (c *checker) checkAPI(surface, passage, path string) {
	method := c.routes[path]
	if method == "" {
		method = http.MethodGet
	}
	probe := path
	if c.helpTopic != "" && (path == "/api/v1/help/{topic}" || path == "/api/v1/help/<topic>") {
		probe = "/api/v1/help/" + c.helpTopic
	}
	resp, err := c.request(method, c.base+template.ReplaceAllString(probe, "check-a"))
	if err != nil {
		c.finding(surface, passage, path, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		var envelope struct{ Error struct{ Code string } }
		_ = json.NewDecoder(resp.Body).Decode(&envelope)
		switch envelope.Error.Code {
		case "ACCOUNT_NOT_FOUND", "JOB_NOT_FOUND":
			// A resource-specific 404 proves the placeholder reached its handler.
		default:
			c.finding(surface, passage, path, errors.New("API route returned 404"))
		}
	}
}

func (c *checker) checkPath(surface, passage, ref string) {
	if ref == "" {
		return
	}
	if _, packaged := c.assets[strings.TrimPrefix(ref, "./")]; packaged || c.literals[ref] && !strings.Contains(ref, "/") {
		return
	}
	path, err := filepath.EvalSymlinks(filepath.Join(c.source, filepath.FromSlash(ref)))
	if err == nil {
		relative, relErr := filepath.Rel(c.source, path)
		if relErr == nil && relative != ".." && !strings.HasPrefix(relative, "../") {
			return
		}
	}
	c.finding(surface, passage, ref, errors.New("path does not exist in the tagged tree or package"))
}

func (c *checker) checkCommand(surface, passage, command string) {
	words := strings.Fields(strings.TrimPrefix(strings.TrimSpace(command), "$ "))
	if len(words) == 0 || strings.HasPrefix(words[0], "#") {
		return
	}
	name := words[0]
	if c.assets[strings.TrimPrefix(name, "./")] {
		if len(words) < 2 || words[1] != "serve" {
			c.finding(surface, passage, command, errors.New("Lachesis command must be serve"))
		}
		return
	}
	info, err := os.Stat(filepath.Join(c.source, name))
	if err != nil || info.Mode()&0111 == 0 {
		c.finding(surface, passage, name, errors.New("command is absent or is not executable in the tagged tree"))
	}
}

func (c *checker) checkText(surface, passage string) {
	for _, ref := range references(passage, recordID) {
		c.finding(surface, passage, ref, errors.New("internal record ID"))
	}
	for _, ref := range references(passage, webURL) {
		c.checkURL(surface, passage, ref)
	}
	text := webURL.ReplaceAllString(passage, " ")
	for _, ref := range references(text, apiPath) {
		c.checkAPI(surface, passage, ref)
	}
	text = apiPath.ReplaceAllString(text, " ")
	for _, match := range flagName.FindAllStringSubmatch(text, -1) {
		flag := strings.TrimLeft(match[1], "-")
		accepted, checked := c.flags[flag]
		if !checked {
			accepted = c.probeFlag(flag)
			c.flags[flag] = accepted
		}
		if !accepted {
			c.finding(surface, passage, match[1], errors.New("flag is not accepted by the candidate"))
		}
	}
}

func (c *checker) checkPaths(surface, passage, text string) {
	text = webURL.ReplaceAllString(text, " ")
	text = apiPath.ReplaceAllString(text, " ")
	for _, ref := range references(text, filePath) {
		c.checkPath(surface, passage, ref)
	}
}

func (c *checker) checkJSON(surface string, body []byte) (hasHost bool, err error) {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return false, fmt.Errorf("decode %s: %w", surface, err)
	}
	var walk func(any, string)
	walk = func(value any, location string) {
		switch v := value.(type) {
		case string:
			hasHost = c.checkHosts(surface, location, v) || hasHost
			c.checkText(surface, v)
			c.checkPaths(surface, v, v)
		case []any:
			for i, item := range v {
				walk(item, fmt.Sprintf("%s[%d]", location, i))
			}
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(v)) {
				field := location + "." + key
				hasHost = c.checkHosts(surface, field+" (key)", key) || hasHost
				for _, ref := range references(key, recordID) {
					c.finding(surface, key, ref, errors.New("internal record ID"))
				}
				if commands, ok := v[key].([]any); key == "commands" && ok {
					for _, value := range commands {
						if command, ok := value.(string); ok {
							c.checkCommand(surface, command, strings.TrimPrefix(command, "run "))
						}
					}
				}
				walk(v[key], field)
			}
		}
	}
	walk(value, "$")
	return hasHost, nil
}

func (c *checker) checkMarkdown(path, name string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fence string
	for i, line := range strings.Split(string(body), "\n") {
		surface := fmt.Sprintf("%s:%d", name, i+1)
		c.checkHosts(name, fmt.Sprintf("line %d", i+1), line)
		if language, ok := strings.CutPrefix(strings.TrimSpace(line), "```"); ok {
			if fence == "" {
				fence = strings.TrimSpace(language) + " code"
			} else {
				fence = ""
			}
			continue
		}
		c.checkText(surface, line)
		c.checkPaths(surface, line, link.ReplaceAllString(line, " "))
		switch fence {
		case "sh code", "bash code", "shell code":
			c.checkCommand(surface, line, line)
		}
		for _, code := range inline.FindAllStringSubmatch(line, -1) {
			if strings.HasPrefix(code[1], "./lachesis ") || strings.HasPrefix(code[1], "lachesis ") {
				c.checkCommand(surface, line, code[1])
			}
		}
		for _, match := range link.FindAllStringSubmatch(line, -1) {
			target := match[1] + match[2]
			u, err := url.Parse(target)
			if err != nil {
				c.finding(surface, line, target, err)
			} else if u.Scheme == "" && !strings.HasPrefix(u.Path, "/api/v1") {
				c.checkPath(surface, line, u.Path)
			}
		}
	}
	return nil
}
