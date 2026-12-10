package genframework

import (
	"strings"
	"testing"
)

// mailboxFixture models New-Mailbox / Set-Mailbox: name goes to New-* only,
// display_name to both, and the rest only to Set-*.
func mailboxFixture() (Config, Resource) {
	cfg, _ := roleGroupFixture()
	r := Resource{
		Noun: "Mailbox", TFName: "mailbox", Description: "A mailbox.",
		SparseWrite: true, SetAfterCreate: true,
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, InCreate: true},
			{TFName: "display_name", Field: "DisplayName", APIName: "DisplayName", Type: TypeString, Computed: true, InCreate: true, InUpdate: true},
			{TFName: "hidden", Field: "Hidden", APIName: "Hidden", Type: TypeBool, Computed: true, PointerParam: true, InUpdate: true},
			{TFName: "mail_tip", Field: "MailTip", APIName: "MailTip", Type: TypeString, Computed: true, InUpdate: true},
			{TFName: "email_addresses", Field: "EmailAddresses", APIName: "EmailAddresses", Type: TypeStringSet, Computed: true, InUpdate: true},
			{TFName: "delegates", Field: "Delegates", APIName: "Delegates", Type: TypeStringSet, Computed: true, InUpdate: true, Delta: true},
			{TFName: "quota", Field: "Quota", APIName: "Quota", Type: TypeString, Computed: true, InUpdate: true, Object: true},
			{TFName: "secret", Field: "Secret", APIName: "Secret", Type: TypeString, Sensitive: true, WriteOnly: true, InUpdate: true},
		},
		Create: Op{Method: "NewMailbox", Params: "NewMailboxParams"},
		Read:   Op{Method: "GetMailbox", Params: "GetMailboxParams", IdentityField: "Identity"},
		Update: Op{Method: "SetMailbox", Params: "SetMailboxParams", IdentityField: "Identity"},
		Delete: Op{Method: "RemoveMailbox", Params: "RemoveMailboxParams", IdentityField: "Identity"},
	}
	return cfg, r
}

// createBody returns the generated Create function.
func createBody(t *testing.T, src string) string {
	t.Helper()
	start := strings.Index(src, ") Create(ctx context.Context")
	end := strings.Index(src, ") Read(ctx context.Context")
	if start < 0 || end < start {
		t.Fatal("Create not found in the generated source")
	}
	return src[start:end]
}

func TestSetAfterCreateSendsSetOnlyAttributes(t *testing.T) {
	cfg, r := mailboxFixture()
	create := createBody(t, genOne(t, cfg, r))
	wantAll(t, create,
		// Inside the block: plan is the planned values, state what New-* left.
		"created := &plan",
		"state := *created",
		"plan := cfg",
		"sp := exo.SetMailboxParams{}",
		"sp.Identity = ident",
		// Sent when configured and different from the read-back.
		"if !config.Hidden.IsNull() && !plan.Hidden.IsUnknown() && !plan.Hidden.Equal(state.Hidden) {",
		"sp.Hidden = plan.Hidden.ValueBoolPointer()",
		"sp.MailTip = plan.MailTip.ValueString()",
		// A set: full replace, or [] to clear.
		"sp.EmailAddresses = append([]string{}, v...)",
		"sp.EmailAddresses = []string{}",
		// A Delta set is cleared with the values read back after New-*, with no second read.
		"if rm := toStringSlice(ctx, state.Delegates, &resp.Diagnostics); len(rm) > 0 {\n\t\t\t\t\tsp.DelegatesDelta = listRemoveDelta(rm)",
		// System.Object: only a non-empty configured value.
		`if config.Quota.ValueString() != "" && !plan.Quota.IsUnknown() && !plan.Quota.Equal(state.Quota) {`,
		"sp.Quota = objectParam(plan.Quota.ValueString())",
		// Write-only: nothing to compare with, sent whenever configured.
		"if !config.Secret.IsNull() && !plan.Secret.IsUnknown() {\n\t\t\tsp.Secret = plan.Secret.ValueString()",
		// One call, with the not-found retry of every main write, only when there is something to send.
		"if followUp && !resp.Diagnostics.HasError() {\n\t\t\tif _, err := resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetMailbox, sp, isNotFound); err != nil {",
		// Then wait for the write to show, and read into the model of the outer scope.
		`"MailTip": cfg.MailTip,`,
		"if !cfg.Hidden.IsUnknown() && !cfg.Hidden.IsNull() && !cfg.Hidden.Equal(state.Hidden) {",
		"r.refresh(ctx, ident, created, &rd, reflected)",
	)
	for _, notWanted := range []string{
		"sp.Name",        // New-* only
		"sp.DisplayName", // New-* took it already
		"current()",      // no second read for a Delta list
		`"DisplayName": cfg.DisplayName`,
	} {
		if strings.Contains(create, notWanted) {
			t.Errorf("Create must not contain %q", notWanted)
		}
	}
	// Order: New-*, read-back, follow-up Set-*, reconcile.
	create = strings.ReplaceAll(create, "\r\n", "\n")
	idx := func(s string) int { return strings.Index(create, s) }
	newCall, first, set, second, rec := idx("r.client.EXO.NewMailbox, p"), idx("r.refresh(ctx, ident, &plan"), idx("r.client.EXO.SetMailbox, sp"), idx("r.refresh(ctx, ident, created"), idx("r.reconcileState(&cfg, &plan)")
	if !(newCall >= 0 && newCall < first && first < set && set < second && second < rec) {
		t.Errorf("want New < read < Set < read < reconcile, got %d, %d, %d, %d, %d", newCall, first, set, second, rec)
	}
}

// A failed follow-up must not fail the create: an error on create makes
// Terraform taint the resource, and the next apply would delete the object that
// was just created.
func TestSetAfterCreateFailureIsAWarning(t *testing.T) {
	cfg, r := mailboxFixture()
	create := createBody(t, genOne(t, cfg, r))
	start := strings.Index(create, "// Follow-up Set-Mailbox")
	end := strings.Index(create, "r.reconcileState(&cfg, &plan)")
	if start < 0 || end < start {
		t.Fatal("follow-up block not found")
	}
	block := create[start:end]
	wantAll(t, block,
		`resp.Diagnostics.AddWarning("Set-Mailbox after New-Mailbox failed",`,
		`resp.Diagnostics.AddWarning("Get-Mailbox after Set-Mailbox failed",`,
		"var rd diag.Diagnostics",
	)
	for _, notWanted := range []string{"AddError", "return\n"} {
		if strings.Contains(block, notWanted) {
			t.Errorf("the follow-up block must not contain %q: the state has to be saved without an error", notWanted)
		}
	}
	// The state is still written after the block.
	wantAll(t, create[end:], "resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)")
}

func TestSetAfterCreateNonSparseGatesOnPlan(t *testing.T) {
	cfg, r := mailboxFixture()
	r.SparseWrite = false
	create := createBody(t, genOne(t, cfg, r))
	wantAll(t, create,
		"if !plan.Hidden.IsNull() && !plan.Hidden.IsUnknown() && !plan.Hidden.Equal(state.Hidden) {",
		`if !plan.Quota.IsUnknown() && plan.Quota.ValueString() != "" && !plan.Quota.Equal(state.Quota) {`,
	)
	if strings.Contains(create, "config.") {
		t.Error("a non-sparse create has no config model")
	}
}

func TestSetAfterCreateIsOptIn(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Resource)
	}{
		{"flag off", func(r *Resource) { r.SetAfterCreate = false }},
		{"nothing Set-only", func(r *Resource) { r.Attributes = r.Attributes[:2] }},
	}
	for _, c := range cases {
		cfg, r := mailboxFixture()
		c.mutate(&r)
		if src := genOne(t, cfg, r); strings.Contains(src, "Follow-up") || strings.Contains(src, "followUp") {
			t.Errorf("%s: no follow-up Set-* expected", c.name)
		}
	}
	// A config resource applies Set-* in Create already, and without a Set op
	// there is nothing to call.
	for name, mutate := range map[string]func(*Resource){
		"config resource": func(r *Resource) { r.Config = true },
		"no Set op":       func(r *Resource) { r.Update = Op{} },
	} {
		_, r := mailboxFixture()
		mutate(&r)
		if got := r.followUpAttrs(); got != nil {
			t.Errorf("%s: no follow-up Set-* expected, got %d attributes", name, len(got))
		}
	}
}
