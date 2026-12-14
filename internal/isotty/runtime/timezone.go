package runtimecfg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HostTimeZone is the host's time zone by its IANA name, such as
// Asia/Tokyo: TZ when it names one, else what /etc/localtime links to. The
// VM is given it, so that an agent there tells the time as the human
// reads it. ok is false when the host does not tell its zone by name, as
// where /etc/localtime is a copy and not a link.
func HostTimeZone() (zone string, ok bool) {
	return timeZoneOf(os.Getenv("TZ"), "/etc/localtime")
}

func timeZoneOf(tz, localtime string) (string, bool) {
	zone := strings.TrimPrefix(tz, ":")
	if zone == "" {
		target, err := filepath.EvalSymlinks(localtime)
		if err != nil {
			return "", false
		}
		_, name, found := strings.Cut(filepath.ToSlash(target), "/zoneinfo/")
		if !found {
			return "", false
		}
		zone = name
	}
	// A name the Go on this host knows is one the VM's zoneinfo has too.
	if _, err := time.LoadLocation(zone); err != nil || zone == "Local" {
		return "", false
	}
	return zone, true
}

// TimeZoneCheck holds when the VM's zone is the one named.
func TimeZoneCheck(zone string) string {
	return fmt.Sprintf(`test "$(timedatectl show -p Timezone --value)" = %s`, ShellQuote(zone))
}

// TimeZoneCommand sets the VM's time zone.
func TimeZoneCommand(zone string) string {
	return "sudo timedatectl set-timezone " + ShellQuote(zone)
}
