package inbox

import (
	"context"
	"testing"
)

// An endpoint with project_ids hears only those projects' events; one without hears every project.
func TestWebhookEndpointProjectScope(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	store.SetSecretCipher(testCipher{})
	user, _ := store.UpsertGitHubUser(ctx, 20, "owner", "", "")
	for _, app := range []string{"widget", "gadget"} {
		if err := store.UpsertApp(ctx, app, app+"-token", "example/"+app); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AssignLegacyProjects(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	var widgetProject string
	if err := store.db.QueryRowContext(ctx, `SELECT project_id FROM apps WHERE name='widget'`).Scan(&widgetProject); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateWebhookEndpoint(ctx, user.ID, "https://example.com/x", nil, WebhookAuthorization{}, []string{"prj_nope"}); err == nil {
		t.Fatal("an unknown project should be refused")
	}
	scoped, _, err := store.CreateWebhookEndpoint(ctx, user.ID, "https://example.com/widget", []string{"error.created"}, WebhookAuthorization{}, []string{widgetProject, widgetProject})
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.ProjectIDs) != 1 || scoped.ProjectIDs[0] != widgetProject {
		t.Fatalf("project_ids=%v", scoped.ProjectIDs)
	}
	all, _, err := store.CreateWebhookEndpoint(ctx, user.ID, "https://example.com/all", []string{"error.created"}, WebhookAuthorization{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"widget-token", "gadget-token"} {
		if _, err := store.Ingest(ctx, token, Notice{Env: "production", Class: "RuntimeError", Message: "boom", Backtrace: []string{"app/x.rb:1"}}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(endpointID string) int {
		var n int
		if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbound_deliveries WHERE endpoint_id=?`, endpointID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(scoped.ID); got != 1 {
		t.Fatalf("scoped endpoint deliveries=%d, want 1 (widget only)", got)
	}
	if got := count(all.ID); got != 2 {
		t.Fatalf("unscoped endpoint deliveries=%d, want 2", got)
	}

	// PATCH without project_ids keeps the scope; an empty list widens it to every project.
	kept, err := store.UpdateWebhookEndpoint(ctx, user.ID, scoped.ID, scoped.URL, scoped.Events, true, nil, nil)
	if err != nil || len(kept.ProjectIDs) != 1 {
		t.Fatalf("kept=%v err=%v", kept.ProjectIDs, err)
	}
	empty := []string{}
	widened, err := store.UpdateWebhookEndpoint(ctx, user.ID, scoped.ID, scoped.URL, scoped.Events, true, nil, &empty)
	if err != nil || len(widened.ProjectIDs) != 0 {
		t.Fatalf("widened=%v err=%v", widened.ProjectIDs, err)
	}
	bad := []string{"prj_nope"}
	if _, err := store.UpdateWebhookEndpoint(ctx, user.ID, scoped.ID, scoped.URL, scoped.Events, true, nil, &bad); err == nil {
		t.Fatal("an unknown project should be refused on update")
	}
}
