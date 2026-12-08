package graphscope

import "testing"

func TestChatTenant(t *testing.T) {
	project := Tenant(3, "project-a", "one")
	if project == "" || project != Tenant(3, "project-a", "two") {
		t.Fatal("same project did not share its namespace")
	}
	for _, other := range []string{Tenant(4, "project-a", "one"), Tenant(3, "project-b", "one"), Tenant(3, "", "project-a"), "user:3"} {
		if other == project {
			t.Fatal("unrelated namespace matched project")
		}
	}
	if Tenant(3, "default", "one") != Tenant(3, "", "one") || Tenant(3, "", "one") == Tenant(3, "", "two") || Tenant(3, "", "") != "" {
		t.Fatal("unknown project must fail closed or use its own session")
	}
}
