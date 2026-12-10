package genframework

import (
	"strings"
	"testing"
)

// TestMemberCollectionWiring checks that a resource with a members sub-collection
// generates the read/update/reconcile plumbing and a retrying member write.
func TestMemberCollectionWiring(t *testing.T) {
	cfg := Config{
		Package: "provider", ClientsImport: "example.com/clients", ClientField: "EXO",
		BindingsImport: "github.com/terraprovider/go-exoscc/exo", BindingsPkg: "exo",
	}
	r := Resource{
		Noun: "RoleGroup", TFName: "role_group", Description: "A role group.",
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
		},
		Create: Op{Method: "NewRoleGroup", Params: "NewRoleGroupParams"},
		Read:   Op{Method: "GetRoleGroup", Params: "GetRoleGroupParams", IdentityField: "Identity"},
		Update: Op{Method: "SetRoleGroup", Params: "SetRoleGroupParams", IdentityField: "Identity"},
		Delete: Op{Method: "RemoveRoleGroup", Params: "RemoveRoleGroupParams", IdentityField: "Identity"},
		Members: &MemberCollection{
			TFName: "members", Field: "Members", Description: "Members.",
			ReadMethod: "GetRoleGroupMember", ReadParams: "GetRoleGroupMemberParams",
			UpdateMethod: "UpdateRoleGroupMember", UpdateParams: "UpdateRoleGroupMemberParams",
			IdentityField: "Identity", MembersField: "Members",
			ReadKeys: []string{"PrimarySmtpAddress", "Name"},
		},
	}
	files, err := Generate(cfg, []Resource{r})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	var res, ds string
	for _, f := range files {
		switch f.Name {
		case "role_group_resource.go":
			res = string(f.Content)
		case "role_group_data_source.go":
			ds = string(f.Content)
		}
	}
	for _, want := range []string{
		"`tfsdk:\"members\"`",
		"func readRoleGroupMembers(ctx context.Context, svc *exo.Service",
		"svc.GetRoleGroupMember(ctx, exo.GetRoleGroupMemberParams{Identity: identity})",
		"getString(mm, \"PrimarySmtpAddress\")",
		"resourcex.RetryWrite(ctx, consistency.Config{}",
		"UpdateRoleGroupMember(ctx, exo.UpdateRoleGroupMemberParams{Identity: ident, Members: mem})",
		"reconcile.KeepSet(cfg.Members, read.Members)",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("resource missing %q", want)
		}
	}
	if !strings.Contains(ds, "readRoleGroupMembers(ctx, d.client.EXO, identity, &data)") {
		t.Error("data source does not read members")
	}
}

// distributionGroupFixture models New-/Set-/Remove-DistributionGroup with their
// member cmdlets: New takes the initial members itself (CreateField), and Set,
// Remove and the member replacement carry the given switches.
func distributionGroupFixture(bypass []Switch) (Config, Resource) {
	cfg := Config{
		Package: "provider", ClientsImport: "example.com/clients", ClientField: "EXO",
		BindingsImport: "github.com/terraprovider/go-exoscc/exo", BindingsPkg: "exo",
	}
	r := Resource{
		Noun: "DistributionGroup", TFName: "distribution_group", Description: "A distribution group.",
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
			{TFName: "notes", Field: "Notes", APIName: "Notes", Type: TypeString, Computed: true, Description: "Notes.", InCreate: true, InUpdate: true},
		},
		Create: Op{Method: "NewDistributionGroup", Params: "NewDistributionGroupParams"},
		Read:   Op{Method: "GetDistributionGroup", Params: "GetDistributionGroupParams", IdentityField: "Identity"},
		Update: Op{Method: "SetDistributionGroup", Params: "SetDistributionGroupParams", IdentityField: "Identity", Switches: bypass},
		Delete: Op{Method: "RemoveDistributionGroup", Params: "RemoveDistributionGroupParams", IdentityField: "Identity", Switches: bypass},
		Members: &MemberCollection{
			TFName: "members", Field: "Members", Description: "Members.",
			ReadMethod: "GetDistributionGroupMember", ReadParams: "GetDistributionGroupMemberParams",
			UpdateMethod: "UpdateDistributionGroupMember", UpdateParams: "UpdateDistributionGroupMemberParams",
			IdentityField: "Identity", MembersField: "Members",
			ReadKeys:       []string{"PrimarySmtpAddress", "Name"},
			UpdateSwitches: bypass,
			CreateField:    "Members",
		},
	}
	return cfg, r
}

// TestMemberCollectionCreateFieldAndSwitches checks the two ways a group that an
// app-only caller does not manage still gets and keeps its members: the members
// go into the New call (CreateField), and every later write carries the switch
// that lifts the manager check (Switches / UpdateSwitches).
func TestMemberCollectionCreateFieldAndSwitches(t *testing.T) {
	cfg, r := distributionGroupFixture([]Switch{{Field: "BypassSecurityGroupManagerCheck", Pointer: true}})
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	const on = "types.BoolValue(true).ValueBoolPointer()"
	for _, want := range []string{
		// Create: the members go in with New.
		"if mem := toStringSlice(ctx, plan.Members, &resp.Diagnostics); len(mem) > 0 {\n\t\tp.Members = mem\n\t}",
		// Update: Set and the member replacement lift the manager check.
		"sp.BypassSecurityGroupManagerCheck = " + on,
		"exo.UpdateDistributionGroupMemberParams{Identity: id, Members: mem, BypassSecurityGroupManagerCheck: " + on + "}",
		// Delete: so does Remove.
		"exo.RemoveDistributionGroupParams{Identity: r.identityOf(state), BypassSecurityGroupManagerCheck: " + on + "}",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("resource missing %q", want)
		}
	}
	// Create makes no second call for the members: the only member write left is
	// the one in Update (keyed by id, not by the ident of a fresh object).
	if strings.Contains(res, "UpdateDistributionGroupMemberParams{Identity: ident") {
		t.Error("Create still replaces the members after New although New takes them")
	}
	if n := strings.Count(res, "UpdateDistributionGroupMember(ctx,"); n != 1 {
		t.Errorf("want 1 Update-DistributionGroupMember call (in Update), got %d", n)
	}
	// New itself carries no switch: Create.Switches declares none.
	if strings.Contains(res, "\tp.BypassSecurityGroupManagerCheck") {
		t.Error("New carries a switch that only Set, Remove and the member replacement declare")
	}

	// A bindings package with plain bool fields gets a plain true.
	r.Update.Switches = []Switch{{Field: "BypassSecurityGroupManagerCheck"}}
	res = generateResource(t, cfg, r, "distribution_group_resource.go")
	if !strings.Contains(res, "sp.BypassSecurityGroupManagerCheck = true\n") {
		t.Error("a non-pointer switch is not sent as a plain true")
	}
}

// TestMemberCollectionWithoutCreateField checks that a members collection
// without CreateField (New-Roster, a made-up cmdlet, takes no members) keeps
// the member write after create, with the switches of the member cmdlet.
func TestMemberCollectionWithoutCreateField(t *testing.T) {
	cfg := Config{
		Package: "provider", ClientsImport: "example.com/clients", ClientField: "EXO",
		BindingsImport: "github.com/terraprovider/go-exoscc/exo", BindingsPkg: "exo",
	}
	r := Resource{
		Noun: "Roster", TFName: "roster", Description: "A roster.",
		Attributes: []Attribute{
			{TFName: "name", Field: "Name", APIName: "Name", Type: TypeString, Required: true, Replace: true, Description: "Name.", InCreate: true},
		},
		Create: Op{Method: "NewRoster", Params: "NewRosterParams"},
		Read:   Op{Method: "GetRoster", Params: "GetRosterParams", IdentityField: "Identity"},
		Update: Op{Method: "SetRoster", Params: "SetRosterParams", IdentityField: "Identity"},
		Delete: Op{Method: "RemoveRoster", Params: "RemoveRosterParams", IdentityField: "Identity"},
		Members: &MemberCollection{
			TFName: "members", Field: "Members", Description: "Members.",
			ReadMethod: "GetRosterMember", ReadParams: "GetRosterMemberParams",
			UpdateMethod: "UpdateRosterMember", UpdateParams: "UpdateRosterMemberParams",
			IdentityField: "Identity", MembersField: "Members",
			ReadKeys:       []string{"Name"},
			UpdateSwitches: []Switch{{Field: "BypassSecurityGroupManagerCheck", Pointer: true}},
		},
	}
	res := generateResource(t, cfg, r, "roster_resource.go")
	const on = "types.BoolValue(true).ValueBoolPointer()"
	for _, want := range []string{
		"exo.UpdateRosterMemberParams{Identity: ident, Members: mem, BypassSecurityGroupManagerCheck: " + on + "}",
		"exo.UpdateRosterMemberParams{Identity: id, Members: mem, BypassSecurityGroupManagerCheck: " + on + "}",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("resource missing %q", want)
		}
	}
	if strings.Contains(res, "p.Members = mem") {
		t.Error("Create passes members to a New cmdlet that was not declared to take them")
	}
	// No switches on Set and Remove: nothing is added there.
	if strings.Contains(res, "sp.BypassSecurityGroupManagerCheck") || !strings.Contains(res, "exo.RemoveRosterParams{Identity: r.identityOf(state)})") {
		t.Error("a switch was sent on an op that declares none")
	}
}

// generateResource returns the content of the file name that Generate writes for r.
func generateResource(t *testing.T, cfg Config, r Resource, name string) string {
	t.Helper()
	files, err := Generate(cfg, []Resource{r})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, f := range files {
		if f.Name == name {
			return string(f.Content)
		}
	}
	t.Fatalf("%s was not generated", name)
	return ""
}
