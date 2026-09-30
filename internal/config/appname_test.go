package config

import "testing"

// TestAppName is task 10.7: the name a report's header puts before the
// app version is SIFT_APP_NAME, "Signal" until the owner sets another,
// trimmed of the spaces a hand-edited .env leaves, and listed with the
// other variables on the settings page.
func TestAppName(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for value, want := range map[string]string{"": "Signal", "   ": "Signal", "App Chats": "App Chats", "  Example  ": "Example"} {
		c, err := Load(env(map[string]string{"SIFT_ADMIN_PASSWORD": "x", "SIFT_APP_NAME": value}))
		if err != nil {
			t.Fatal(err)
		}
		if c.AppName != want {
			t.Errorf("SIFT_APP_NAME=%q gives %q, want %q", value, c.AppName, want)
		}
	}
	c, _ := Load(env(map[string]string{"SIFT_ADMIN_PASSWORD": "x", "SIFT_APP_NAME": "App Chats"}))
	found := false
	for _, v := range c.Vars() {
		if v.Name == "SIFT_APP_NAME" {
			found = v.Value == "App Chats"
		}
	}
	if !found {
		t.Error("the settings page does not list SIFT_APP_NAME with its value")
	}
}
