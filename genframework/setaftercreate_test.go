package genframework

import (
	"os"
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

// TestSetAfterCreateSendsSetOnlyAttributes checks the follow-up Set-*: it sits
// between New-* and the one read-back, is keyed by the identity of the create
// response, and sends every configured Set-only attribute without comparing it
// with anything, since nothing is read yet.
func TestSetAfterCreateSendsSetOnlyAttributes(t *testing.T) {
	cfg, r := mailboxFixture()
	create := strings.ReplaceAll(methodBody(t, genOne(t, cfg, r), "Create"), "\r\n", "\n")
	wantAll(t, create,
		`ident := firstNonEmptyStr(getString(obj, "Identity"), getString(obj, "Guid"), getString(obj, "Name"))`,
		"var reflected func(map[string]any) bool",
		"sp := exo.SetMailboxParams{}",
		"sp.Identity = ident",
		// Sent when configured.
		"if !config.Hidden.IsNull() && !plan.Hidden.IsUnknown() {\n\t\t\tif !plan.Hidden.IsUnknown() {\n\t\t\t\tsp.Hidden = plan.Hidden.ValueBoolPointer()",
		"if !config.MailTip.IsNull() && !plan.MailTip.IsUnknown() {\n\t\t\tsp.MailTip = plan.MailTip.ValueString()",
		// A full-replace set: as configured, [] included.
		"if !config.EmailAddresses.IsNull() && !plan.EmailAddresses.IsUnknown() {\n\t\t\tsp.EmailAddresses = append([]string{}, toStringSlice(ctx, plan.EmailAddresses, &fd)...)",
		// A Delta set can only add here: sent when it has values.
		"if !config.Delegates.IsNull() && !plan.Delegates.IsUnknown() {\n\t\t\tif v := toStringSlice(ctx, plan.Delegates, &fd); len(v) > 0 {\n\t\t\t\tsp.Delegates = append([]string{}, v...)",
		// System.Object: only a non-empty configured value.
		"if config.Quota.ValueString() != \"\" && !plan.Quota.IsUnknown() {\n\t\t\tsp.Quota = objectParam(plan.Quota.ValueString())",
		// Write-only: sent like the others, and remembered for a failure.
		"if !config.Secret.IsNull() && !plan.Secret.IsUnknown() {\n\t\t\twriteOnly = true\n\t\t\tsp.Secret = plan.Secret.ValueString()",
		// One call, with the not-found retry of every main write, only when there is something to send.
		"case !followUp:\n",
		"default:\n\t\t\tif _, err := resourcex.RetryWriteCall(ctx, consistency.Config{}, r.client.EXO.SetMailbox, sp, isNotFound); err != nil {",
		// The read-back waits for what was sent, whatever the object held before.
		"reflected = reconcile.ReflectsFields(map[string]types.String{\n\t\t\t\t\t\"MailTip\": cfg.MailTip,\n\t\t\t\t}, getString)",
		"if !cfg.Hidden.IsUnknown() && !cfg.Hidden.IsNull() {\n\t\t\t\t\tprev, want := reflected, cfg.Hidden.ValueBool()",
		"if !r.refresh(ctx, ident, &plan, &resp.Diagnostics, reflected) {",
	)
	for _, notWanted := range []string{
		"sp.Name",        // New-* only
		"sp.DisplayName", // New-* took it already
		"state := ",      // nothing is read yet: no comparison,
		"Equal(",         // no skipping of a value New-* may have left,
		"Delta = ",       // and no values to remove from a Delta list
		"current()",
		`"DisplayName": cfg.DisplayName`,
		`"Secret": cfg.Secret`, // no read ever shows a write-only value
	} {
		if strings.Contains(create, notWanted) {
			t.Errorf("Create must not contain %q", notWanted)
		}
	}
	// Order: New-*, follow-up Set-*, the one read-back, reconcile.
	idx := func(s string) int { return strings.Index(create, s) }
	newCall, set, read, rec := idx("r.client.EXO.NewMailbox, p"), idx("r.client.EXO.SetMailbox, sp"), idx("r.refresh(ctx, ident, &plan"), idx("r.reconcileState(&cfg, &plan)")
	if !(newCall >= 0 && newCall < set && set < read && read < rec) {
		t.Errorf("want New < Set < read < reconcile, got %d, %d, %d, %d", newCall, set, read, rec)
	}
	if n := strings.Count(create, "r.refresh("); n != 1 {
		t.Errorf("want one read-back in Create, got %d", n)
	}
}

// TestSetAfterCreateIdentityIsName checks that the follow-up of a resource
// whose identity is the planned name is keyed by that name, which is never
// empty.
func TestSetAfterCreateIdentityIsName(t *testing.T) {
	cfg, r := mailboxFixture()
	r.IdentityIsName = true
	create := methodBody(t, genOne(t, cfg, r), "Create")
	ident, set := strings.Index(create, "ident := plan.Identity.ValueString()"), strings.Index(create, "sp.Identity = ident")
	if ident < 0 || set < ident {
		t.Errorf("the follow-up must be keyed by the planned identity:\n%s", create)
	}
	if strings.Contains(create, `case ident == "":`) {
		t.Error("a planned identity needs no check for an empty one")
	}
}

// TestSetAfterCreateCarriesUpdateSwitches checks that the follow-up Set-* is
// sent with the switches of the Update op, and that the switches alone do not
// cause the call.
func TestSetAfterCreateCarriesUpdateSwitches(t *testing.T) {
	cfg, r := mailboxFixture()
	r.Update.Switches = []Switch{{Field: "BypassSecurityGroupManagerCheck", Pointer: true}}
	create := methodBody(t, genOne(t, cfg, r), "Create")
	sp := strings.Index(create, "sp := exo.SetMailboxParams{}")
	sw := strings.Index(create, "sp.BypassSecurityGroupManagerCheck = ")
	gate := strings.Index(create, "followUp := false")
	if sp < 0 || sw < sp || gate < sw {
		t.Fatalf("the follow-up must set the switch between the params and the followUp gate:\n%s", create)
	}
	if strings.Count(create, "followUp = true") == 0 || strings.Contains(create[sw:gate], "followUp = true") {
		t.Fatalf("a switch must not cause the follow-up call:\n%s", create)
	}
	// The call still waits for an attribute: its gate lies between the switch
	// and the call.
	skip, call := strings.Index(create, "case !followUp:"), strings.Index(create, "r.client.EXO.SetMailbox, sp")
	if skip < gate || call < skip {
		t.Fatalf("the follow-up call must be skipped when only the switch is set:\n%s", create)
	}
	// Without a Set-only attribute there is no follow-up to carry it.
	r.Attributes = r.Attributes[:2]
	if create := methodBody(t, genOne(t, cfg, r), "Create"); strings.Contains(create, "BypassSecurityGroupManagerCheck") {
		t.Errorf("Create carries a Set switch although it sends no Set-*:\n%s", create)
	}
}

// followUpBlock returns the follow-up block of the generated Create and what
// follows it, from the read-back on.
func followUpBlock(t *testing.T, create string) (block, rest string) {
	t.Helper()
	create = strings.ReplaceAll(create, "\r\n", "\n")
	start := strings.Index(create, "// Follow-up Set-Mailbox")
	end := strings.Index(create, "if !r.refresh(ctx, ident, &plan, &resp.Diagnostics, reflected) {")
	if start < 0 || end < start {
		t.Fatal("follow-up block not found")
	}
	return create[start:end], create[end:]
}

// TestSetAfterCreateFollowUpOnlyWhenAssigned checks that the follow-up call is
// caused only by an assignment to its params. A configured attribute that
// leaves them untouched, which is an empty Delta list, must not cause a Set-*
// without settings.
func TestSetAfterCreateFollowUpOnlyWhenAssigned(t *testing.T) {
	cfg, r := mailboxFixture()
	block, _ := followUpBlock(t, methodBody(t, genOne(t, cfg, r), "Create"))
	lines := strings.Split(block, "\n")
	sets := 0
	for i, line := range lines {
		if strings.TrimSpace(line) != "followUp = true" {
			continue
		}
		sets++
		if prev := strings.TrimSpace(lines[i-1]); !strings.HasPrefix(prev, "sp.") || !strings.Contains(prev, " = ") {
			t.Errorf("followUp is set after %q, which assigns no field of the params", prev)
		}
	}
	// One per follow-up attribute.
	if sets != 6 {
		t.Errorf("want 6 assignments that cause the follow-up, got %d:\n%s", sets, block)
	}
	// The Delta list: the assignment of its values is the only one, so an empty
	// list assigns nothing.
	wantAll(t, block, "if v := toStringSlice(ctx, plan.Delegates, &fd); len(v) > 0 {\n\t\t\t\tsp.Delegates = append([]string{}, v...)\n\t\t\t\tfollowUp = true\n\t\t\t}\n\t\t}\n")
}

// TestSetAfterCreateFailureIsAWarning checks that nothing in the follow-up
// block can fail the create. Create goes on to save the state, and a state
// saved together with an error makes Terraform taint the resource: the next
// apply would delete the object that was just created. After the block an error
// always returns before the state is saved.
func TestSetAfterCreateFailureIsAWarning(t *testing.T) {
	cfg, r := mailboxFixture()
	block, rest := followUpBlock(t, methodBody(t, genOne(t, cfg, r), "Create"))
	wantAll(t, block,
		`resp.Diagnostics.AddWarning("Set-Mailbox after New-Mailbox failed",`,
		// A value that cannot be converted is a warning too, and nothing is sent.
		"var fd diag.Diagnostics",
		"case fd.HasError():\n\t\t\tfor _, d := range fd.Errors() {\n\t\t\t\tresp.Diagnostics.AddWarning(\"Set-Mailbox after New-Mailbox not sent\",",
		// So is a create response without an identity to send the Set-* to.
		"case ident == \"\":\n\t\t\tresp.Diagnostics.AddWarning(\"Set-Mailbox after New-Mailbox not sent\",",
		// So is a private state that cannot take the key.
		"for _, d := range resp.Private.SetKey(ctx, \"set_after_create_pending\", []byte(\"true\")) {\n\t\t\t\tresp.Diagnostics.AddWarning(d.Summary(), d.Detail())",
	)
	for _, notWanted := range []string{"AddError", "return\n", "&resp.Diagnostics", "resp.Diagnostics.Append"} {
		if strings.Contains(block, notWanted) {
			t.Errorf("the follow-up block must not contain %q: the state has to be saved without an error", notWanted)
		}
	}
	// A failed Set-* leaves reflected nil: the read-back then only waits for
	// the object, not for values that were never written.
	if n := strings.Count(block, "reflected = "); n != 2 || strings.Index(block, "reflected = ") < strings.Index(block, "} else {") {
		t.Errorf("reflected must be set only after the Set-* went through:\n%s", block)
	}
	// From the read-back on, every error returns before the state is saved.
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		if strings.Contains(line, "resp.Diagnostics.AddError(") && strings.TrimSpace(lines[i+1]) != "return" {
			t.Errorf("an error after the follow-up does not return: %s", strings.TrimSpace(line))
		}
	}
	wantAll(t, rest,
		"if !r.refresh(ctx, ident, &plan, &resp.Diagnostics, reflected) {\n\t\tif resp.Diagnostics.HasError() {\n\t\t\treturn\n\t\t}",
		"readMailbox(ctx, obj, &plan)\n\t}\n\tr.reconcileState(&cfg, &plan)\n\tresp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)",
	)

	// Without a set among the follow-up attributes nothing is converted.
	r.Attributes = append(r.Attributes[:4:4], r.Attributes[6:]...)
	block, _ = followUpBlock(t, methodBody(t, genOne(t, cfg, r), "Create"))
	wantAll(t, block, "\t\tswitch {\n\t\tcase !followUp:\n")
	if strings.Contains(block, "fd") {
		t.Errorf("no conversion diagnostics expected without a set:\n%s", block)
	}
}

// TestSetAfterCreateWriteOnlyRetry checks the private state key for write-only
// follow-up attributes. Nothing reads such an attribute, and the state records
// the configured value, so after a follow-up that did not go through no plan
// would send it again. Create therefore sets the key when a configured
// write-only attribute was part of such a follow-up, and Read, on finding the
// key, drops the write-only values from the state and clears the key.
func TestSetAfterCreateWriteOnlyRetry(t *testing.T) {
	cfg, r := mailboxFixture()
	r.Attributes = append(r.Attributes,
		Attribute{TFName: "publish", Field: "Publish", APIName: "Publish", Type: TypeBool, WriteOnly: true, PointerParam: true, InUpdate: true},
		Attribute{TFName: "tokens", Field: "Tokens", APIName: "Tokens", Type: TypeStringSet, WriteOnly: true, InUpdate: true},
		// Write-only, but New-* takes it: not part of the follow-up.
		Attribute{TFName: "password", Field: "Password", APIName: "Password", Type: TypeString, Sensitive: true, WriteOnly: true, InCreate: true, InUpdate: true},
	)
	src := genOne(t, cfg, r)
	block, _ := followUpBlock(t, methodBody(t, src, "Create"))
	wantAll(t, block,
		"writeOnly, failed := false, false",
		// Each configured write-only attribute counts, sent or not.
		"if !config.Secret.IsNull() && !plan.Secret.IsUnknown() {\n\t\t\twriteOnly = true\n",
		"if !config.Publish.IsNull() && !plan.Publish.IsUnknown() {\n\t\t\twriteOnly = true\n",
		"if !config.Tokens.IsNull() && !plan.Tokens.IsUnknown() {\n\t\t\twriteOnly = true\n",
		"if failed && writeOnly {",
		// The warning says what happens to a write-only setting.
		"drops the recorded value of a write-only setting, which cannot be read, and shows the missing settings as an in-place update. Error: \"+err.Error())",
	)
	// Every way the follow-up can fall short: not converted, no identity, Set-* failed.
	if n := strings.Count(block, "failed = true"); n != 3 {
		t.Errorf("want failed set on 3 paths, got %d:\n%s", n, block)
	}
	if n := strings.Count(block, "writeOnly = true"); n != 3 {
		t.Errorf("want writeOnly set for the 3 write-only follow-up attributes, got %d", n)
	}
	// No read shows a write-only value, so the read-back does not wait for one.
	if strings.Contains(block, "cfg.Secret") || strings.Contains(block, "cfg.Publish") {
		t.Errorf("the read-back must not wait for a write-only attribute:\n%s", block)
	}
	read := methodBody(t, src, "Read")
	wantAll(t, read,
		"if pending, _ := req.Private.GetKey(ctx, \"set_after_create_pending\"); len(pending) > 0 {\n"+
			"\t\tstate.Secret = types.StringNull()\n"+
			"\t\tstate.Publish = types.BoolNull()\n"+
			"\t\tstate.Tokens = types.SetNull(types.StringType)\n"+
			"\t\tresp.Diagnostics.Append(resp.Private.SetKey(ctx, \"set_after_create_pending\", nil)...)\n\t}\n"+
			"\tresp.Diagnostics.Append(resp.State.Set(ctx, &state)...)",
	)
	if strings.Contains(read, "state.Password") {
		t.Error("Read must keep a write-only value that New-* took")
	}

	// No write-only attribute in the follow-up: no private state code at all,
	// and the warnings do not mention one.
	for name, mutate := range map[string]func(*Resource){
		"no write-only attribute":   func(r *Resource) { r.Attributes = r.Attributes[:7] },
		"write-only taken by New-*": func(r *Resource) { r.Attributes = append(r.Attributes[:7:7], r.Attributes[10]) },
		"flag off":                  func(r *Resource) { r.SetAfterCreate = false },
	} {
		_, plain := mailboxFixture()
		plain.Attributes = append([]Attribute(nil), r.Attributes...)
		mutate(&plain)
		src := genOne(t, cfg, plain)
		for _, notWanted := range []string{"Private", "set_after_create_pending", "writeOnly", "failed :=", "failed = true", "write-only"} {
			if strings.Contains(src, notWanted) {
				t.Errorf("%s: the generated resource must not contain %q", name, notWanted)
			}
		}
	}
}

// TestSetAfterCreateNonSparseGatesOnPlan checks that a resource that has no
// config model takes "configured" from the plan: known and not null.
func TestSetAfterCreateNonSparseGatesOnPlan(t *testing.T) {
	cfg, r := mailboxFixture()
	r.SparseWrite = false
	create := methodBody(t, genOne(t, cfg, r), "Create")
	wantAll(t, create,
		"if !plan.Hidden.IsNull() && !plan.Hidden.IsUnknown() {\n",
		"if !plan.Quota.IsUnknown() && plan.Quota.ValueString() != \"\" {\n",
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
		src := genOne(t, cfg, r)
		if strings.Contains(src, "Follow-up") || strings.Contains(src, "followUp") {
			t.Errorf("%s: no follow-up Set-* expected", c.name)
		}
		// The read-back then waits for the object only, as without the flag.
		wantAll(t, methodBody(t, src, "Create"), "if !r.refresh(ctx, ident, &plan, &resp.Diagnostics, nil) {")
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

const widgetGolden = "internal/followuptest/provider/widget_resource.go"

// widgetFixture is the resource of the follow-up fixture package: New-Widget
// takes only the name, every setting goes to Set-Widget, and publish is never
// read back.
func widgetFixture() (Config, Resource) {
	const fx = "github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/"
	cfg := Config{Package: "provider", ClientsImport: fx + "clients", ClientField: "Svc", BindingsImport: fx + "svc", BindingsPkg: "svc"}
	r := Resource{
		Noun: "Widget", TFName: "widget", Description: "A widget.",
		SparseWrite: true, SetAfterCreate: true,
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
			{TFName: "hidden", Field: "Hidden", APIName: "Hidden", Type: TypeBool, Computed: true, PointerParam: true, Description: "Hidden.", InUpdate: true},
			{TFName: "aliases", Field: "Aliases", APIName: "Aliases", Type: TypeStringSet, Computed: true, Description: "Aliases.", InUpdate: true},
			{TFName: "owners", Field: "Owners", APIName: "Owners", Type: TypeStringSet, Computed: true, Description: "Owners.", InUpdate: true, Delta: true},
			{TFName: "publish", Field: "Publish", APIName: "Publish", Type: TypeBool, WriteOnly: true, PointerParam: true, Description: "Publish.", InUpdate: true},
		},
		Create: Op{Method: "NewWidget", Params: "NewWidgetParams"},
		Read:   Op{Method: "GetWidget", Params: "GetWidgetParams", IdentityField: "Identity"},
		Update: Op{Method: "SetWidget", Params: "SetWidgetParams", IdentityField: "Identity"},
		Delete: Op{Method: "RemoveWidget", Params: "RemoveWidgetParams", IdentityField: "Identity"},
	}
	return cfg, r
}

// TestSetAfterCreateGolden pins a generated resource with a follow-up Set-* to
// the fixture package, which compiles it against a fake service and runs the
// lifecycle test (internal/followuptest/provider). Regenerate with -update.
func TestSetAfterCreateGolden(t *testing.T) {
	cfg, r := widgetFixture()
	res := generateResource(t, cfg, r, "widget_resource.go")
	if *update {
		if err := os.WriteFile(widgetGolden, []byte(res), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden, err := os.ReadFile(widgetGolden)
	if err != nil {
		t.Fatal(err)
	}
	if string(golden) != res {
		t.Errorf("%s is stale; run go test ./genframework -run TestSetAfterCreateGolden -update", widgetGolden)
	}
}
