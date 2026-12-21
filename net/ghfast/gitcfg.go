package ghfast

import (
	"os/exec"
	"strings"
)

// GitOrigin is the address of a clone's origin, as git has it.
func GitOrigin(clone string) (string, error) {
	out, err := exec.Command("git", "-C", clone, "remote", "get-url", "origin").Output()
	return strings.TrimSpace(string(out)), err
}

// GitProxy is the clone's http.proxy (socks5h://127.0.0.1:1080, say), the line git itself goes
// out on; empty when it has none.
func GitProxy(clone string) string {
	out, _ := exec.Command("git", "-C", clone, "config", "--get", "http.proxy").Output()
	return strings.TrimSpace(string(out))
}
