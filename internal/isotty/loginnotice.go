package isotty

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/aws"
	"github.com/yazawa/isotty/internal/isotty/host/login"
	"github.com/yazawa/isotty/internal/isotty/host/wake"
)

// loginPoll is how often the daemon looks at the logins: a login is told
// of hours before the wake it is short for.
const loginPoll = 5 * time.Minute

// wakeLogins are the logins on the host that a wake of the project needs:
// gcloud to start the VM, and AWS where the project's agents act on AWS
// with the human's `aws login`.
func wakeLogins(homeDir, projectHash string) ([]login.Login, error) {
	cfg, err := LoadLoginConfig(homeDir)
	if err != nil {
		return nil, err
	}
	var logins []login.Login
	if lasts := cfg.GcloudLasts(); lasts != 0 {
		gcloud, err := login.Gcloud(lasts)
		if err != nil {
			return nil, err
		}
		logins = append(logins, gcloud)
	}
	if lasts := cfg.AWSLasts(); lasts != 0 {
		if _, err := os.Stat(aws.HostConfigPath(homeDir, projectHash)); err == nil {
			host, err := aws.LoadHostConfig(homeDir, projectHash)
			if err != nil {
				return nil, err
			}
			awsLogin, ok, err := login.AWS(host.Profile, lasts)
			if err != nil {
				return nil, err
			}
			if ok {
				logins = append(logins, awsLogin)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return logins, nil
}

// describeShortLogin says of a login that it is expected to end before a
// wake.
func describeShortLogin(l login.Login) string {
	if l.Started.IsZero() {
		return fmt.Sprintf("%s is logged out", l.Name)
	}
	return fmt.Sprintf("the %s login is expected to end %s", l.Name, l.Ends().Local().Format("01/02 15:04"))
}

// tellShortLogins tells the human of each login that is short for a wake,
// once for a login and a wake.
func (d *daemon) tellShortLogins(now time.Time) error {
	consents, err := wake.Consents(d.homeDir)
	if err != nil {
		return err
	}
	told, err := login.LoadTold(d.homeDir, now)
	if err != nil {
		return err
	}
	for _, consent := range consents {
		requests, err := wake.Load(d.homeDir, consent.ProjectHash)
		if err != nil {
			return err
		}
		if len(requests) == 0 {
			continue
		}
		logins, err := wakeLogins(d.homeDir, consent.ProjectHash)
		if err != nil {
			d.log(consent.ProjectPath, "look at the logins: %v", err)
			continue
		}
		for _, request := range requests {
			for _, l := range logins {
				this := login.Told{Login: l.Name, Started: l.Started, Wake: request.ID, At: request.At}
				if request.GivenUp || !l.Short(request.At, now) || slices.ContainsFunc(told, func(t login.Told) bool {
					return t.Login == this.Login && t.Started.Equal(this.Started) && t.Wake == this.Wake && t.At.Equal(this.At)
				}) {
					continue
				}
				message := fmt.Sprintf("%s, before the wake of %s at %s. `%s` from now on lasts until then.",
					describeShortLogin(l), filepath.Base(consent.ProjectPath), request.At.Local().Format("01/02 15:04"), l.Again)
				d.log(consent.ProjectPath, "wake %s: %s", request.ID, message)
				if err := showNotice("isotty: log in before a wake", message); err != nil {
					d.log(consent.ProjectPath, "the notification was not shown: %v", err)
				}
				told = append(told, this)
			}
		}
	}
	return login.SaveTold(d.homeDir, told)
}

// showNotice shows a notification on the host's desktop, which stays in
// the Notification Center for a human who is away. Another system than
// macOS has none that IsoTTY knows: the daemon's log and `isotty schedule
// status` tell there.
var showNotice = func(title, message string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	out, err := exec.Command("osascript", "-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", title, message).CombinedOutput()
	if err != nil {
		return fmt.Errorf("osascript: %w %s", err, out)
	}
	return nil
}

func (d *daemon) serveLoginNotices() {
	for {
		if err := d.tellShortLogins(time.Now()); err != nil {
			d.log("", "tell of the logins: %v", err)
		}
		select {
		case <-d.stop:
			return
		case <-time.After(loginPoll):
		}
	}
}
