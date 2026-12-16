package runconfig

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAWSProfiles(t *testing.T) {
	tests := []struct {
		name        string
		config      string
		credentials string
		want        []string
	}{
		{"none", "", "", []string{}},
		{
			"config sections",
			"[default]\nregion=eu\n[profile dev]\n[profile  prod ]\n[sso-session corp]\n[services s]\n[plain]\n# [profile hidden]\n",
			"",
			[]string{"default", "dev", "prod"},
		},
		{
			"credentials and duplicates",
			"[profile dev]\naws_secret_access_key=SECRET\n",
			"[dev]\naws_access_key_id=KEY\n[ci]\n; comment\n[default] # note\n",
			[]string{"ci", "default", "dev"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
			for name, body := range map[string]string{"config": tt.config, "credentials": tt.credentials} {
				if body == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := AWSProfiles(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("AWSProfiles() = %v, want %v", got, tt.want)
			}
		})
	}
}
