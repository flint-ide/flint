package runconfig

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// AWSProfiles lists the profile names of the AWS CLI's config and credentials
// files (AWS_CONFIG_FILE / AWS_SHARED_CREDENTIALS_FILE honoured), sorted and
// without duplicates. Only section headers are read: the values (keys,
// tokens) never leave the scanner. A missing file contributes nothing.
func AWSProfiles() []string {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	for _, p := range sectionNames(awsFile("AWS_CONFIG_FILE", home, "config"), true) {
		seen[p] = true
	}
	for _, p := range sectionNames(awsFile("AWS_SHARED_CREDENTIALS_FILE", home, "credentials"), false) {
		seen[p] = true
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func awsFile(env, home, name string) string {
	if p := os.Getenv(env); p != "" {
		return p
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".aws", name)
}

// sectionNames returns the profile names of one file. In the config file a
// profile is [default] or [profile x]; other sections ([sso-session x],
// [services x]) are not profiles. In the credentials file every [x] is one.
func sectionNames(path string, config bool) []string {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		end := strings.Index(line, "]")
		if !strings.HasPrefix(line, "[") || end < 0 {
			continue
		}
		name := strings.TrimSpace(line[1:end])
		if config {
			fields := strings.Fields(name)
			switch {
			case len(fields) == 1 && fields[0] == "default":
				name = "default"
			case len(fields) == 2 && fields[0] == "profile":
				name = fields[1]
			default:
				continue
			}
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}
