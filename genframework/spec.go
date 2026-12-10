// Package genframework generates terraform-plugin-framework resource code (and
// docs) from a normalized, provider-agnostic resource description.
//
// It is deliberately decoupled from any particular API client: the client calls
// a generated resource makes are carried as data (package name, method name,
// params type name), so the same engine serves the cmdlet-backed providers
// (Exchange Online, Purview) and, in future, a REST-backed one (Teams). A
// provider supplies a small frontend that turns its own catalog/metadata into
// []Resource and calls Generate.
//
// Generated resources lean on the shared runtime — reconcile, resourcex and
// go-msadmin/consistency — plus a small set of provider-local helpers that form
// the generation contract (see Config).
package genframework

// AttrType is the Terraform attribute type an attribute maps to.
type AttrType int

const (
	TypeString    AttrType = iota // types.String  <- string / *.guid
	TypeBool                      // types.Bool    <- switch / bool
	TypeStringSet                 // types.Set of String <- []string (nil = not sent, empty = sent as [] to clear)
	TypeInt                       // types.Int64   <- int / *int64
)

// Attribute is one resource attribute derived from a cmdlet parameter (and its
// read-back field).
type Attribute struct {
	TFName      string   // snake_case Terraform attribute name
	Field       string   // Go field name on the model and the params struct (PascalCase)
	APIName     string   // read-back object field name (PascalCase)
	Type        AttrType // Terraform/Go type
	Required    bool     // Required (mandatory create key)
	Computed    bool     // Computed (server-populated / normalised)
	Sensitive   bool     // Sensitive value
	Replace     bool     // RequiresReplace (create-time-only)
	Description string   // schema description
	InCreate    bool     // pass to the create params
	InUpdate    bool     // pass to the update params
	// Object is true when the underlying cmdlet parameter is a PowerShell
	// System.Object (an `any` field in the generated bindings). Such fields are
	// only assigned when non-empty, so an empty string is not marshalled as a
	// value. Object attributes are always TypeString.
	Object bool
	// WriteOnly marks an attribute the API accepts on write but never returns on
	// read (e.g. a site script's Content). The generated readInto skips it, so a
	// refresh never clobbers the configured/state value; create/update still send
	// it and reconcile keeps the configured value authoritative. An unconfigured
	// non-Required one is stored as null after apply. With Replace on a
	// TypeString, an empty state value (e.g. after import) does not force
	// replacement: setting the value then only records it.
	WriteOnly bool
	// PointerParam is true when the binding's params field is a pointer
	// (*bool / *string) rather than a value — the case for tri-state
	// (Nullable<T>) APIs like the Teams config surface, where an explicit false /
	// "" must be distinguishable from unset. Create/update then pass
	// ValueBoolPointer() / ValueStringPointer().
	//
	// Also set it for the go-exoscc typed bindings, which bind typed (non-switch)
	// bool and integer params as *bool / *int64 so false / 0 can be sent.
	//
	// ValueBoolPointer()/ValueInt64Pointer()/ValueStringPointer() return a pointer
	// to the zero value for an *unknown* plan value (an unconfigured
	// Optional+Computed attribute on create), so the generated write leaves a
	// pointer field nil while its plan value is unknown. Resource.SparseWrite
	// additionally omits fields the operator did not configure (create) or did not
	// change (update); set it together with PointerParam so a read-back false / 0
	// is not re-sent on every update.
	PointerParam bool
	// Delta marks a TypeStringSet whose Set params also carry a companion
	// <Field>Delta field (go-exoscc: Set-* params that are System.Object with docs
	// type MultiValuedProperty). These APIs ignore an empty list, so clearing needs
	// a Remove delta. When the planned set is empty, a Set-* write sends
	// <Field>Delta = listRemoveDelta(<current values>), and nothing when there
	// are none. The values are the server's rather than those of the state,
	// which holds the configured (not normalized) strings: Update, the Create of
	// a Config resource and the AdoptIdentity branch re-read the object for
	// them. A non-empty set is still sent as a full replace, and New-* never
	// sends a delta. Neither does the follow-up Set-* of Create
	// (SetAfterCreate): it runs before the new object is read, so an empty
	// planned set sends nothing there.
	Delta bool
	// StateField names a string read-back property the attribute is read from
	// instead of APIName.
	//
	// TypeBool: the property encodes the bool, by default as "Enabled"/"Disabled"
	// (e.g. a rule's State). The read maps StateField == StateValue
	// (case-insensitive, default "Enabled") to true and falls back to the bool
	// APIName property when StateField is absent from the object.
	//
	// TypeString: requires StateMap.
	StateField string
	// StateValue is the StateField value that reads as true for a TypeBool
	// attribute, e.g. "SharedMailbox" for New-Mailbox -Shared read from
	// RecipientTypeDetails. Empty means "Enabled".
	StateValue string
	// StateMap reads a TypeString attribute from StateField through a value map
	// (keys compared case-insensitively); absent or unmapped values read as "".
	// E.g. Set-Mailbox -Type from RecipientTypeDetails: {"SharedMailbox":
	// "Shared", "UserMailbox": "Regular", ...}. The Update refresh waits until the
	// mapped value shows the write.
	StateMap map[string]string
	// ChangesWith lists the TF names of attributes whose change also changes
	// this attribute's read-back value (e.g. Set-Mailbox -Type changes the
	// shared/room switches read from RecipientTypeDetails). When one of them
	// changes and this attribute is unconfigured, the plan marks it unknown
	// instead of keeping the state value, so the apply reads it back. TypeBool,
	// Computed only.
	ChangesWith []string
	// ChangeError makes a planned change of a Replace attribute on an existing
	// object fail the plan with this message instead of replacing it, for
	// attributes whose replacement destroys data (e.g. a mailbox type switch).
	// Leaving the attribute unconfigured never fails. Destroying and re-creating
	// the object stays possible as a separate step. TypeBool only, and not
	// WriteOnly: the guard compares with the read-back state value.
	ChangeError string
	// Toggle manages a bool attribute through companion Enable-/Disable- cmdlets
	// (e.g. Enable-SafeLinksRule / Disable-SafeLinksRule -Identity) because
	// Set-* does not accept it. The attribute is updated in place: after the main
	// Set-* write, Update calls the matching cmdlet when the planned value
	// changed. Create still passes it to New-* (InCreate). TypeBool only, and
	// neither Replace nor InUpdate (it is never written into the Set params).
	// Not supported on Config or AdoptIdentity resources, whose create path
	// applies Set-* and would ignore it.
	Toggle *Toggle
}

// Toggle names the companion cmdlets that switch a bool attribute on and off.
type Toggle struct {
	EnableMethod  string // e.g. "EnableSafeLinksRule"
	EnableParams  string // e.g. "EnableSafeLinksRuleParams"
	DisableMethod string // e.g. "DisableSafeLinksRule"
	DisableParams string // e.g. "DisableSafeLinksRuleParams"
	IdentityField string // params field the object is targeted with (default "Identity")
}

// Op is a client operation binding: the generated code calls
// r.client.<Config.ClientField>.<Method>(ctx, <Config.BindingsPkg>.<Params>{...}).
type Op struct {
	Method string // e.g. "NewRoleGroup"
	Params string // e.g. "NewRoleGroupParams"
	// IdentityField is the params field the op targets the object with (e.g.
	// "Identity", "PlaceMailboxId", "ScheduleId"). Empty means the op takes no
	// key — it applies org-wide (e.g. Set-AvailabilityConfig). Not used by
	// Create (New rarely takes a key).
	IdentityField string
	// Switches are boolean parameters sent as true with the op's write calls.
	// They are for parameters that are no setting of the object but tell the
	// service how to run the cmdlet, e.g. -BypassSecurityGroupManagerCheck on
	// Set- and Remove-DistributionGroup: the provider acts as an administrator,
	// and an app-only caller is never a manager of the group it changes.
	//
	// They are emitted on:
	//   - Create: the New-* call;
	//   - Update: every Set-* call, which is the one in Update, the Create of a
	//     Config resource, the AdoptIdentity branch of Create and the follow-up
	//     of Create (Resource.SetAfterCreate);
	//   - Delete: the Remove-* call.
	//
	// The member replacement takes its own (MemberCollection.UpdateSwitches).
	// No other call carries switches, so Generate rejects them where they would
	// be dropped: on Read, on any op of an Assignment or DataSourceOnly
	// resource, and on Create and Delete of a Config resource. A switch must
	// name a field the op does not already fill (an attribute it sends, its
	// identity).
	Switches []Switch
}

// Switch is a boolean cmdlet parameter the generated code sends as true with
// the calls listed at Op.Switches and MemberCollection.UpdateSwitches.
type Switch struct {
	Field   string // params field, e.g. "BypassSecurityGroupManagerCheck"
	Pointer bool   // the field is a *bool (typed bindings) rather than a bool
}

// MemberCollection describes a members sub-collection managed by companion
// cmdlets (Get-<Noun>Member to read, Update-<Noun>Member -Members to replace the
// whole set — e.g. RoleGroupMember, DistributionGroupMember). It is exposed as a
// single "members" set attribute whose values are member identities.
type MemberCollection struct {
	TFName        string // Terraform attribute name, e.g. "members"
	Field         string // model field name, e.g. "Members"
	Description   string
	ReadMethod    string   // e.g. "GetRoleGroupMember"
	ReadParams    string   // e.g. "GetRoleGroupMemberParams"
	UpdateMethod  string   // e.g. "UpdateRoleGroupMember"
	UpdateParams  string   // e.g. "UpdateRoleGroupMemberParams"
	IdentityField string   // key param on the member cmdlets, e.g. "Identity"
	MembersField  string   // set param on Update-<Noun>Member, e.g. "Members"
	ReadKeys      []string // read-back object fields for a member's identity, e.g. ["PrimarySmtpAddress","Name"]
	// UpdateSwitches are sent as true with every Update-<Noun>Member call (in
	// Create, its AdoptIdentity branch and Update), e.g.
	// -BypassSecurityGroupManagerCheck: without it Exchange lets only a manager
	// of the group replace its members, and a group created app-only has none
	// unless one is configured. Get-<Noun>Member carries no switches.
	UpdateSwitches []Switch
	// CreateField, when set, names the params field of the New cmdlet that takes
	// the initial members (e.g. "Members" on New-DistributionGroup). Create then
	// passes the configured members with New and makes no Update-<Noun>Member
	// call: the object exists with its members after one call, so a failing
	// member write cannot leave an object behind that is missing from state.
	// The AdoptIdentity branch of Create makes no New call and still replaces
	// the members. Generate rejects it on a Config resource and without a
	// Create op, where no New call exists.
	CreateField string
}

// Resource is a normalized description of one resource to generate.
type Resource struct {
	Noun        string // API noun, e.g. "RoleGroup"
	TFName      string // resource suffix, e.g. "role_group" -> <provider>_role_group
	Description string
	// IdentityReadField is an extra read-back object field to source the identity
	// value from when the key is not the generic "Identity" (e.g.
	// "PlaceMailboxId"). May be empty.
	IdentityReadField string
	Attributes        []Attribute
	Create            Op
	Read              Op
	Update            Op
	Delete            Op
	// Members, when non-nil, adds a members sub-collection managed by companion
	// cmdlets.
	Members *MemberCollection

	// Config marks a Get+Set config object (no New/Remove): Create adopts the
	// existing config by applying Set, Update applies Set, and Delete is a no-op
	// (the config persists). Create/Read use the Update/Read ops accordingly.
	Config bool
	// Singleton marks an org-wide config with no identity (e.g.
	// Set-AdminAuditLogConfig): Read/Update take no key and there is no identity
	// input. When false on a Config resource, identity is a required input that
	// references the existing object (e.g. Set-CASMailbox -Identity <mailbox>).
	Singleton bool
	// DataSourceOnly emits only a (self-contained) data source, no managed
	// resource — for read-only Get nouns. Only Read and Attributes are used.
	DataSourceOnly bool
	// RawJSON makes a DataSourceOnly data source schema-less: it exposes the
	// looked-up object as id/identity/name/display_name plus a `json` attribute
	// holding the whole object (json-encoded). Used for Get-only nouns whose
	// property schema is not machine-readable. Attributes are ignored.
	RawJSON bool
	// IdentityIsName marks a CRUD resource whose New cmdlet is keyed by the same
	// -Identity that Get/Set/Remove use — i.e. the identity IS the user-chosen
	// name, with no separate Name attribute (the Teams -Cs*Policy family:
	// New-CsTeamsMeetingPolicy -Identity <name>). The identity attribute becomes a
	// Required, RequiresReplace input and is passed to Create via
	// Create.IdentityField (default "Identity").
	IdentityIsName bool
	// AdoptIdentity, when non-empty, names a reserved identity that is a
	// pre-existing tenant singleton which cannot be created or removed (the Teams
	// per-policy-type "Global" default). For an IdentityIsName resource whose
	// declared identity equals AdoptIdentity, Create adopts the existing object by
	// applying Set instead of New (so no manual `terraform import` is needed), and
	// Delete drops it from state instead of calling Remove. Empty disables it — so
	// custom instances (identity != AdoptIdentity) keep normal New/Remove CRUD.
	AdoptIdentity string
	// Plural, when true, additionally emits a plural ("list") data source that
	// calls Get-<Noun> with no key and returns every object as a read-only list
	// of nested objects (attribute named after the pluralised TFName, e.g.
	// role_groups). Reuses the singular's <noun>Model element + read<Noun> mapper.
	// Not meaningful for Singleton configs (there is only one object).
	Plural bool
	// SparseWrite makes create/update send only the fields the operator actually
	// set, matching how the PowerShell cmdlets behave (they touch only the
	// parameters you pass). Create omits attributes whose plan value is unknown or
	// null; update omits attributes unchanged from prior state. Without it, update
	// re-sends every known value, including ones that were only read back. With
	// pointer fields (Attribute.PointerParam) a read-back false / 0 is then sent
	// explicitly, and the API can reject it: the Teams API returns 403 for
	// permission-gated toggles, and Exchange rejects a 0 read back for a
	// deprecated property it no longer returns (e.g. Set-HostedContentFilterPolicy
	// -EndUserSpamNotificationFrequency, valid range 1-15). Set it whenever the
	// bindings use pointer fields (Teams, and the go-exoscc typed bindings).
	SparseWrite bool
	// SetAfterCreate makes Create write the configured attributes that only
	// Set-* accepts (InUpdate and not InCreate, e.g. Set-Mailbox
	// -HiddenFromAddressListsEnabled) with one follow-up Set-* call, sent right
	// after New-* and before the object is read back. Without it such an
	// attribute is accepted in the configuration but not sent on create: the
	// state records the configured value, and only the update planned by the
	// next run writes it.
	//
	// The call is keyed by the identity from the create response, or by the
	// planned identity with IdentityIsName, and retries not-found like every
	// main write, since the new object may not have reached every server yet.
	// It sends every configured attribute of that kind, whatever New-* left:
	// nothing is read yet to compare with. An Object attribute is sent when
	// non-empty, a set as configured ([] included), a Delta set only when it has
	// values (an empty one would need a Remove delta of values not read yet).
	// Unconfigured attributes are not sent, and the call is skipped when nothing
	// was put into its params. The one read-back that follows waits until it
	// shows what was sent, as the read after an Update does.
	//
	// A follow-up that does not go through (a value that cannot be converted, a
	// create response without an identity, a failed Set-*) is reported as a
	// warning, not as an error. The object exists by then, and Create reads it
	// and saves the state: a state saved together with an error makes Terraform
	// taint the resource and replace (delete and re-create) it on the next
	// apply. The state keeps the configured values, as Terraform requires of a
	// create. The next refresh reads the real ones, so the next plan shows the
	// missing settings as an in-place update. A WriteOnly attribute is never
	// read, so for it Create sets a key in the resource's private state, and the
	// next Read drops the recorded value (null) and clears the key, with the
	// same effect on the plan. Only resources with a WriteOnly attribute among
	// those of the follow-up get this code.
	//
	// Ignored on Config resources (their Create applies Set-* already), on the
	// AdoptIdentity branch, on Assignment resources and without an Update op.
	SetAfterCreate bool

	// Assignment marks a per-user policy-assignment resource: it manages the grant
	// of a named policy instance to a single user (Grant-Cs<Type>Policy) rather
	// than an object with its own New/Get/Set/Remove lifecycle. The generated
	// resource has just two inputs — `user` (Required, RequiresReplace) and
	// `policy_name` (Required, updatable):
	//
	//   - Create/Update call the grant op (Create.Method/Params) with the user in
	//     Create.IdentityField (default "Identity") and the instance name in the
	//     PolicyName param, then poll the read until the assignment is effective
	//     (grants are asynchronous — see AssignmentPolicyType).
	//   - Delete calls the same grant op with PolicyName="" (unassign → the user
	//     reverts to the tenant-global default).
	//   - Read derives the effective assignment via AssignmentUserRead; an empty
	//     result (no explicit assignment / global) removes the resource from state.
	//
	// Only Create (the grant Op), AssignmentPolicyType and AssignmentUserRead are
	// consulted; Attributes/Read/Update/Delete/Members and the other object-mode
	// flags are ignored. No data source is emitted for an assignment resource.
	Assignment bool
	// AssignmentPolicyType is the API policy-type discriminator the grant targets
	// and the read filters on, e.g. "TeamsMeetingPolicy". Required when Assignment
	// is true.
	AssignmentPolicyType string
	// AssignmentUserRead names the read helper on the bindings service that returns
	// a user's effective assignment for AssignmentPolicyType, with signature
	// func(ctx context.Context, user, policyType string) (string, error) (empty ⇒
	// no explicit assignment). Defaults to "EffectiveUserPolicy" when empty.
	AssignmentUserRead string
	// AssignmentGroup switches an Assignment resource from a per-user grant to a
	// group grant (Grant-Cs<Type> -Group <id> -PolicyName <name> -Rank <n>). The
	// generated resource has `group_id` (Required, RequiresReplace, UUID),
	// `policy_name` (Required) and `rank` (Required, >= 1, updatable):
	//
	//   - Create/Update read the number of group assignments of the type
	//     (AssignmentGroupCount), call the grant op with the group in
	//     Create.IdentityField (default "Group"), PolicyName and Rank (*int64),
	//     then poll AssignmentGroupRead until the name and the rank match. Teams
	//     places a rank beyond that number (one more for a group without an
	//     assignment) last, so the wait expects that rank and warns (the next
	//     refresh shows it as drift). Lower ranks created later in the same apply,
	//     in whatever order Terraform runs them, converge on the next run, and a
	//     rank that stays beyond the number warns on every apply. A grant that is
	//     not confirmed on consecutive reads fails the apply; after Create the
	//     state is still saved, so Terraform taints the resource.
	//   - Read stores the rank Teams reports, so a rank renumbered by another
	//     assignment of the same type is drift; an empty name removes the resource.
	//   - Delete grants with no PolicyName (null unassign) and waits until the read
	//     shows the assignment gone.
	//
	// Ranks are dense per policy type, so the resource serializes its calls per
	// policy type within the provider process. Requires Assignment.
	AssignmentGroup bool
	// AssignmentGroupRead names the read helper on the bindings service that
	// returns a group's assignment for AssignmentPolicyType, with signature
	// func(ctx context.Context, groupID, policyType string) (name string, rank int64, err error)
	// (name == "" ⇒ no assignment). Defaults to "GroupPolicyAssignment".
	AssignmentGroupRead string
	// AssignmentGroupCount names the helper on the bindings service that counts
	// the group assignments of AssignmentPolicyType, with signature
	// func(ctx context.Context, policyType string) (int64, error). Defaults to
	// "GroupPolicyAssignmentCount".
	AssignmentGroupCount string
}

// Config carries the provider-level constants shared by all generated files and
// the generation contract the provider must satisfy.
type Config struct {
	// Package is the Go package name for generated files (e.g. "provider").
	Package string
	// ClientsImport is the import path of the provider's clients package, which
	// must expose a *clients.Client with a field named ClientField.
	ClientsImport string
	// ClientField is the field on *clients.Client that holds the bindings
	// service (e.g. "EXO").
	ClientField string
	// TenantField is the string field on *clients.Client that holds the tenant
	// id (e.g. "TenantID"). Group assignment resources key their per-policy-type
	// lock on it, so provider aliases for different tenants do not wait on each
	// other. Empty: one lock per policy type across all tenants.
	TenantField string
	// BindingsImport is the import path of the generated bindings (e.g.
	// "github.com/terraprovider/go-exoscc/exo").
	BindingsImport string
	// BindingsPkg is that package's name (e.g. "exo").
	BindingsPkg string
	// WriteConflict names a provider helper func(error) bool that reports a
	// write the service rejected only because a parallel write to the same
	// tenant won, e.g. Teams answering concurrent New-/Set-/Remove-Cs*Policy
	// calls with HTTP 409 errorCode 40904 (create conflict), 40902 (update
	// conflict) or 40903 (delete conflict), from one etag-guarded document per
	// policy type and tenant. When set, the main New, Set, Toggle and Remove calls retry it
	// with exponential backoff and full jitter (resourcex.RetryConflict), on a
	// budget separate from the not-found retry. It must not match an error that
	// retrying cannot fix, such as Teams' 409 errorCode 40901 "already exists".
	// Empty: no conflict retry, and the output is unchanged.
	WriteConflict string

	// The provider must supply these helpers (generation contract), typically in
	// a hand-written helpers.go:
	//   firstObject(v []map[string]any) map[string]any
	//   getString(map[string]any, string) string
	//   getStringSlice(map[string]any, string) []string
	//   getBool(map[string]any, string) bool
	//   firstNonEmptyStr(...string) string
	//   isNotFound(error) bool
	//   <WriteConflict>(error) bool                      (when WriteConflict is set)
	//   getInt(map[string]any, string) int64              (when any TypeInt attribute)
	//   getStateBool(obj map[string]any, stateField, boolField string) bool
	//     (when any StateField attribute: stateField == "Enabled" case-insensitively,
	//     else the bool boolField when stateField is absent)
	//   getObjectJSON(map[string]any, string) string     (when any Object attribute)
	//   objectParam(string) any                          (when any Object attribute)
	//   toStringSlice(context.Context, types.Set, *diag.Diagnostics) []string
	//     (must return nil for a null or unknown set)
	//   stringSetValue(context.Context, []string) types.Set
	//   listRemoveDelta([]string) <delta>                (when any Delta attribute;
	//     returns the bindings' delta value, e.g. &adminapi.StringDelta{Remove: v})
	// and a *clients.Client passed via ResourceData.
}
