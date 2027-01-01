package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var hostToken = regexp.MustCompile(`[A-Za-z]+`)
var quotedDiagnostic = regexp.MustCompile(`"(?:[^"\\\r\n]|\\[^\r\n])*"`)

type hostInventory map[[sha256.Size]byte]bool

func loadHostInventory(path string) (hostInventory, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	hosts := hostInventory{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var digest [sha256.Size]byte
		if len(line) != hex.EncodedLen(len(digest)) {
			return nil, fmt.Errorf("invalid host digest at inventory line %d", i+1)
		}
		if _, err := hex.Decode(digest[:], []byte(line)); err != nil {
			return nil, fmt.Errorf("invalid host digest at inventory line %d", i+1)
		}
		hosts[digest] = true
	}
	return hosts, nil
}

func (hosts hostInventory) redact(text string) string {
	return hostToken.ReplaceAllStringFunc(text, func(token string) string {
		if hosts[sha256.Sum256([]byte(strings.ToLower(token)))] {
			return "[redacted]"
		}
		return token
	})
}

// Candidate errors can include JSON strings. Decode those before matching so a
// preceding JSON escape (such as a newline) cannot mask the start of a word.
func (hosts hostInventory) redactDiagnostic(text string) string {
	return hosts.redact(quotedDiagnostic.ReplaceAllStringFunc(text, func(quoted string) string {
		var decoded string
		if err := json.Unmarshal([]byte(quoted), &decoded); err != nil {
			return quoted
		}
		if redacted := hosts.redact(decoded); redacted != decoded {
			encoded, _ := json.Marshal(redacted)
			return string(encoded)
		}
		return quoted
	}))
}

func (c *checker) checkHosts(surface, location, passage string) bool {
	for _, token := range hostToken.FindAllString(passage, -1) {
		digest := sha256.Sum256([]byte(strings.ToLower(token)))
		if !c.hosts[digest] {
			continue
		}
		passageDigest := sha256.Sum256([]byte(passage))
		surface, location = c.hosts.redact(surface), c.hosts.redact(location)
		if c.allows(passage, passageDigest) {
			fmt.Printf("Check A allowed %s: internal host name at %s (passage sha256:%x)\n", surface, location, passageDigest)
			return true
		}
		c.failures++
		fmt.Fprintf(os.Stderr, "Check A %s: internal host name at %s (passage sha256:%x)\n", surface, location, passageDigest)
		return true
	}
	return false
}
