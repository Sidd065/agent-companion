package main

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// plistDict reads the top-level <dict> of a property list into key → text (nested dicts as "key.key").
func plistDict(t *testing.T, plist string) map[string]string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(plist))
	out := map[string]string{}
	var keys []string // the key that each open <dict> is the value of
	var key string
	var arr []string
	inArray := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("the plist is not well-formed XML: %v\n%s", err, plist)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "key":
				var s string
				if err := dec.DecodeElement(&s, &el); err != nil {
					t.Fatal(err)
				}
				key = strings.Join(append(append([]string{}, keys...), s), ".")
			case "string", "integer":
				var s string
				if err := dec.DecodeElement(&s, &el); err != nil {
					t.Fatal(err)
				}
				if inArray {
					arr = append(arr, s)
				} else {
					out[key] = s
				}
			case "true", "false":
				out[key] = el.Name.Local
			case "array":
				inArray, arr = true, nil
			case "dict":
				if key != "" {
					keys = append(keys, key[strings.LastIndex(key, ".")+1:])
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "array":
				inArray = false
				out[key] = strings.Join(arr, "\x00")
			case "dict":
				if len(keys) > 0 {
					keys = keys[:len(keys)-1]
				}
			}
		}
	}
	return out
}

func TestLaunchdPlist(t *testing.T) {
	spec := launchdSpec{
		Exe:     "/Users/ana/.local/bin/agentc",
		Home:    "/Users/ana",
		Path:    "/Users/ana/.local/bin:/opt/homebrew/bin:/usr/bin:/bin",
		TmpDir:  "/var/folders/q2/p1t6rgxj5fj32g1dc7dmd49r0000gn/T/",
		Lang:    "de_DE.UTF-8",
		LogFile: "/Users/ana/Library/Logs/agentc/agentc.log",
	}
	d := plistDict(t, launchdPlist(spec))
	want := map[string]string{
		"Label":                       "dev.agentc.agentc",
		"ProgramArguments":            "/Users/ana/.local/bin/agentc\x00serve",
		"WorkingDirectory":            "/Users/ana",
		"EnvironmentVariables.PATH":   spec.Path,
		"EnvironmentVariables.HOME":   "/Users/ana",
		"EnvironmentVariables.TMPDIR": spec.TmpDir,
		"EnvironmentVariables.LANG":   "de_DE.UTF-8",
		"RunAtLoad":                   "true",
		"KeepAlive":                   "true",
		"AbandonProcessGroup":         "true", // stopping the daemon leaves tmux and the tunnel running
		"ExitTimeOut":                 "60",
		"ThrottleInterval":            "3",
		"ProcessType":                 "Interactive",
		"StandardOutPath":             spec.LogFile,
		"StandardErrorPath":           spec.LogFile,
	}
	for k, v := range want {
		if d[k] != v {
			t.Errorf("%s = %q, want %q", k, d[k], v)
		}
	}
	if len(d) != len(want) {
		t.Errorf("the plist has %d entries, want %d: %v", len(d), len(want), d)
	}
}

func TestLaunchdPlistEscapesWhatXMLWouldRead(t *testing.T) {
	spec := launchdSpec{
		Exe:     `/Users/a&b/<bin>/agentc`,
		Home:    `/Users/a&b`,
		Path:    `/Users/a&b/.local/bin:/opt/"odd"/bin`,
		LogFile: `/Users/a&b/Library/Logs/agentc/agentc.log`,
	}
	plist := launchdPlist(spec)
	d := plistDict(t, plist)
	if got := d["ProgramArguments"]; got != spec.Exe+"\x00serve" {
		t.Errorf("ProgramArguments = %q", got)
	}
	if got := d["EnvironmentVariables.PATH"]; got != spec.Path {
		t.Errorf("PATH = %q, want %q", got, spec.Path)
	}
	// And the PATH can be read back by the next install.
	if got := plistPath(plist); got != spec.Path {
		t.Errorf("plistPath = %q, want %q", got, spec.Path)
	}
	// No TMPDIR and no language given: the first is left to launchd, the second has a default.
	if _, has := d["EnvironmentVariables.TMPDIR"]; has {
		t.Error("an empty TMPDIR was written")
	}
	if d["EnvironmentVariables.LANG"] != "en_US.UTF-8" {
		t.Errorf("LANG = %q", d["EnvironmentVariables.LANG"])
	}
}

func TestPlistPathOfSomethingElse(t *testing.T) {
	if got := plistPath("<plist><dict><key>Label</key><string>x</string></dict></plist>"); got != "" {
		t.Errorf("plistPath = %q for a plist without PATH", got)
	}
	if got := plistPath(""); got != "" {
		t.Errorf("plistPath of nothing = %q", got)
	}
}

func TestLaunchdPath(t *testing.T) {
	there := map[string]bool{
		"/opt/homebrew/bin": true, "/opt/homebrew/sbin": true, "/usr/local/bin": true,
		"/usr/bin": true, "/bin": true, "/usr/sbin": true, "/sbin": true,
		"/Users/ana/.npm-global/bin": true, "/Users/ana/.cargo/bin": true,
	}
	isDir := func(d string) bool { return there[d] }

	// A first install from the user's own shell.
	got := launchdPath("/Users/ana", "", "/Users/ana/.cargo/bin:/usr/bin:/bin:/gone/bin:relative/bin::/usr/bin", isDir)
	want := "/Users/ana/.local/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/Users/ana/.cargo/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	if got != want {
		t.Errorf("first install:\n got %s\nwant %s", got, want)
	}

	// An upgrade from a poor shell (ssh, the laptop app) keeps the directory an agent was installed to.
	previous := "/Users/ana/.local/bin:/opt/homebrew/bin:/Users/ana/.npm-global/bin:/usr/bin:/bin"
	got = launchdPath("/Users/ana", previous, "/usr/bin:/bin:/usr/sbin:/sbin", isDir)
	want = "/Users/ana/.local/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/Users/ana/.npm-global/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	if got != want {
		t.Errorf("upgrade:\n got %s\nwant %s", got, want)
	}

	// An Intel Mac has no /opt/homebrew; a directory that has gone is dropped.
	delete(there, "/opt/homebrew/bin")
	delete(there, "/opt/homebrew/sbin")
	delete(there, "/Users/ana/.npm-global/bin")
	got = launchdPath("/Users/ana", previous, "", isDir)
	want = "/Users/ana/.local/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	if got != want {
		t.Errorf("Intel:\n got %s\nwant %s", got, want)
	}
}

func TestLaunchdFilesAreWhereMacOSLooks(t *testing.T) {
	if got := launchdPlistPath("/Users/ana"); got != "/Users/ana/Library/LaunchAgents/dev.agentc.agentc.plist" {
		t.Errorf("plist path = %q", got)
	}
	if got := launchdLogFile("/Users/ana"); got != "/Users/ana/Library/Logs/agentc/agentc.log" {
		t.Errorf("log file = %q", got)
	}
}
