package genframework

import (
	"strings"
	"testing"
)

const (
	switchOn    = "types.BoolValue(true).ValueBoolPointer()"
	bypassField = "BypassSecurityGroupManagerCheck"
)

// twoSwitches is one switch on a *bool field and one on a plain bool field.
func twoSwitches() []Switch {
	return []Switch{{Field: bypassField, Pointer: true}, {Field: "Force"}}
}

// methodBody returns the generated method name of the resource, up to the next
// top-level function.
func methodBody(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, ") "+name+"(ctx context.Context")
	if start < 0 {
		t.Fatalf("%s not found in the generated source", name)
	}
	body := src[start:]
	if end := strings.Index(body, "\nfunc "); end >= 0 {
		body = body[:end]
	}
	return body
}

// TestSwitchesOnNew checks that Create.Switches go into the New call, and only
// there.
func TestSwitchesOnNew(t *testing.T) {
	cfg, r := distributionGroupFixture(nil)
	r.Create.Switches = twoSwitches()
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	create := methodBody(t, res, "Create")
	set := strings.Index(create, "\tp."+bypassField+" = "+switchOn+"\n\tp.Force = true\n")
	call := strings.Index(create, "r.client.EXO.NewDistributionGroup, p")
	if set < 0 || call < set {
		t.Errorf("New must carry the switches of Create, set before the call:\n%s", create)
	}
	for _, other := range []string{"Update", "Delete"} {
		if body := methodBody(t, res, other); strings.Contains(body, bypassField) || strings.Contains(body, "Force") {
			t.Errorf("%s carries a switch that only Create declares", other)
		}
	}
}

// TestSwitchesMoreThanOne checks that every switch of a list is sent, in the
// declared order, as assignments on Set and as fields of the Remove and member
// replacement literals.
func TestSwitchesMoreThanOne(t *testing.T) {
	cfg, r := distributionGroupFixture(twoSwitches())
	res := generateResource(t, cfg, r, "distribution_group_resource.go")
	wantAll(t, methodBody(t, res, "Update"),
		"\tsp."+bypassField+" = "+switchOn+"\n\tsp.Force = true\n",
		"exo.UpdateDistributionGroupMemberParams{Identity: id, Members: mem, "+bypassField+": "+switchOn+", Force: true}",
	)
	wantAll(t, methodBody(t, res, "Delete"),
		"exo.RemoveDistributionGroupParams{Identity: r.identityOf(state), "+bypassField+": "+switchOn+", Force: true}",
	)
}

// TestSwitchesOnAdoptBranch checks that the Set and the member replacement of
// the AdoptIdentity branch of Create carry the switches. The branch makes no
// New call, so it replaces the members even when New takes them (CreateField).
func TestSwitchesOnAdoptBranch(t *testing.T) {
	cfg, r := distributionGroupFixture(twoSwitches())
	r.IdentityIsName, r.SparseWrite, r.AdoptIdentity = true, true, "Global"
	create := methodBody(t, generateResource(t, cfg, r, "distribution_group_resource.go"), "Create")
	start := strings.Index(create, `if plan.Identity.ValueString() == "Global" {`)
	end := strings.Index(create, "p := exo.NewDistributionGroupParams{}")
	if start < 0 || end < start {
		t.Fatalf("adopt branch not found:\n%s", create)
	}
	adopt, rest := create[start:end], create[end:]
	wantAll(t, adopt,
		"\t\tsp."+bypassField+" = "+switchOn+"\n\t\tsp.Force = true\n",
		"r.client.EXO.SetDistributionGroup, sp",
		"exo.UpdateDistributionGroupMemberParams{Identity: ident, Members: mem, "+bypassField+": "+switchOn+", Force: true}",
	)
	// The New path sends neither: the switches belong to Set and to the member
	// replacement, and New takes the members itself.
	if strings.Contains(rest, bypassField) || strings.Contains(rest, "UpdateDistributionGroupMember(") {
		t.Errorf("the New path of Create must carry no Set or member switch:\n%s", rest)
	}
}

// TestSwitchesOnConfigCreate checks that the Set a Config resource applies in
// Create carries the switches of the Update op, like the one in Update.
func TestSwitchesOnConfigCreate(t *testing.T) {
	for _, singleton := range []bool{true, false} {
		cfg, r := configResource(singleton)
		r.Update.Switches = twoSwitches()
		res := generateResource(t, cfg, r, "audit_config_resource.go")
		for _, method := range []string{"Create", "Update"} {
			body := methodBody(t, res, method)
			set := strings.Index(body, "\tsp."+bypassField+" = "+switchOn+"\n\tsp.Force = true\n")
			call := strings.Index(body, "r.client.EXO.SetAuditConfig, sp")
			if set < 0 || call < set {
				t.Errorf("singleton=%v: the Set in %s must carry the switches:\n%s", singleton, method, body)
			}
		}
	}
}

// TestSwitchValidation checks that Generate rejects switches and a members
// CreateField that no generated call would carry, and switches that name a
// field the call already fills.
func TestSwitchValidation(t *testing.T) {
	bypass := []Switch{{Field: bypassField, Pointer: true}}
	group := func(mutate func(*Resource)) func() Resource {
		return func() Resource {
			_, r := distributionGroupFixture(bypass)
			mutate(&r)
			return r
		}
	}
	config := func(mutate func(*Resource)) func() Resource {
		return func() Resource {
			_, r := configResource(false)
			mutate(&r)
			return r
		}
	}
	for _, c := range []struct {
		name     string
		resource func() Resource
		want     string
	}{
		// A switch without a field would render an assignment to nothing.
		{"empty field on Create", group(func(r *Resource) { r.Create.Switches = []Switch{{}} }), "Create.Switches: a Switch needs a Field"},
		{"empty field on Update", group(func(r *Resource) { r.Update.Switches = []Switch{{Pointer: true}} }), "Update.Switches: a Switch needs a Field"},
		{"empty field on Delete", group(func(r *Resource) { r.Delete.Switches = []Switch{{}} }), "Delete.Switches: a Switch needs a Field"},
		{"empty field on the member replacement", group(func(r *Resource) { r.Members.UpdateSwitches = []Switch{{}} }), "Members.UpdateSwitches: a Switch needs a Field"},
		{"listed twice", group(func(r *Resource) { r.Update.Switches = append(r.Update.Switches, r.Update.Switches[0]) }), "Update.Switches: " + bypassField + " is listed twice"},

		// A switch on a field the same call already fills would overwrite it.
		{"attribute sent by New", group(func(r *Resource) { r.Create.Switches = []Switch{{Field: "Notes"}} }), "Create.Switches: Notes is already sent as attribute notes"},
		{"members sent by New", group(func(r *Resource) { r.Create.Switches = []Switch{{Field: "Members"}} }), "Create.Switches: Members is already sent as the members"},
		{"identity sent by New", group(func(r *Resource) {
			r.IdentityIsName = true
			r.Create.Switches = []Switch{{Field: "Identity"}}
		}), "Create.Switches: Identity is already sent as the identity"},
		{"attribute sent by Set", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Notes"}} }), "Update.Switches: Notes is already sent as attribute notes"},
		{"delta companion sent by Set", group(func(r *Resource) {
			r.Attributes = append(r.Attributes, Attribute{TFName: "owners", Field: "Owners", APIName: "Owners", Type: TypeStringSet, Computed: true, InUpdate: true, Delta: true})
			r.Update.Switches = []Switch{{Field: "OwnersDelta"}}
		}), "Update.Switches: OwnersDelta is already sent as attribute owners"},
		{"identity sent by Set", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Identity"}} }), "Update.Switches: Identity is already sent as the identity"},
		{"identity sent by Remove", group(func(r *Resource) { r.Delete.Switches = []Switch{{Field: "Identity"}} }), "Delete.Switches: Identity is already sent as the identity"},
		{"members sent by the member replacement", group(func(r *Resource) { r.Members.UpdateSwitches = []Switch{{Field: "Members"}} }), "Members.UpdateSwitches: Members is already sent as the members"},
		// An attribute only New sends does not collide with a switch on Set.
		{"attribute not sent by the op", group(func(r *Resource) { r.Update.Switches = []Switch{{Field: "Name"}} }), ""},

		// Switches where no call carries them.
		{"Read", group(func(r *Resource) { r.Read.Switches = bypass }), "Read.Switches: a read sends no switches"},
		{"New of a Config resource", config(func(r *Resource) { r.Create.Switches = bypass }), "Create.Switches: a Config resource has no New call"},
		{"Remove of a Config resource", config(func(r *Resource) { r.Delete.Switches = bypass }), "Delete.Switches: a Config resource has no Remove call"},
		{"Set of a Config resource", config(func(r *Resource) { r.Update.Switches = bypass }), ""},
		{"grant of an Assignment resource", func() Resource {
			_, r := groupAssignmentFixture()
			r.AssignmentGroup = false
			r.Create.Switches = bypass
			return r
		}, "Create.Switches: an Assignment resource sends no switches"},
		{"grant of a group Assignment resource", func() Resource {
			_, r := groupAssignmentFixture()
			r.Create.Switches = bypass
			return r
		}, "Create.Switches: an Assignment resource sends no switches"},
		{"DataSourceOnly resource", group(func(r *Resource) { r.DataSourceOnly = true }), "Update.Switches: a DataSourceOnly resource only reads"},

		// CreateField without a New call to take the members.
		{"CreateField on a Config resource", group(func(r *Resource) { r.Config = true }), "Members.CreateField requires a Create op and cannot be combined with Config"},
		{"CreateField without a Create op", group(func(r *Resource) { r.Create = Op{} }), "Members.CreateField requires a Create op and cannot be combined with Config"},
	} {
		cfg, _ := distributionGroupFixture(nil)
		_, err := Generate(cfg, []Resource{c.resource()})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: want no error, got %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: want the error %q, got %v", c.name, c.want, err)
		}
	}
}
