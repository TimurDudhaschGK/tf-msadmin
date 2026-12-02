package genframework

import (
	"strings"
	"testing"
)

// TestSettleReadsRaisesUpdateReads verifies that an attribute with SettleReads
// raises the post-update read count only when it changed, through refreshN,
// while refresh keeps its signature for every other caller.
func TestSettleReadsRaisesUpdateReads(t *testing.T) {
	cfg, r := roleGroupFixture()
	r.Attributes[2].SettleReads = 4 // display_name
	src := genOne(t, cfg, r)
	wantAll(t, src,
		"func (r *roleGroupResource) refresh(ctx context.Context, identity string, m *roleGroupModel, diags *diag.Diagnostics, reflected func(map[string]any) bool) bool {\n\treturn r.refreshN(ctx, identity, m, diags, reflected, resourcex.ReflectedReads)\n}",
		"func (r *roleGroupResource) refreshN(ctx context.Context, identity string, m *roleGroupModel, diags *diag.Diagnostics, reflected func(map[string]any) bool, reads int) bool {",
		"resourcex.LoadUntilN(ctx, consistency.Config{}, get, reflected, reads)",
		"\treads := resourcex.ReflectedReads\n",
		"\tif !cfg.DisplayName.IsUnknown() && !cfg.DisplayName.IsNull() && !cfg.DisplayName.Equal(state.DisplayName) && reads < 4 {\n\t\treads = 4\n\t}\n",
		"\tr.refreshN(ctx, id, &plan, &resp.Diagnostics, reflected, reads)\n",
	)
	if strings.Contains(src, "reads < 4 {\n\t\treads = 4\n\t}\n\tif !cfg.Description") {
		t.Error("only the SettleReads attribute may raise the count")
	}
}

// Without SettleReads the output is unchanged: no refreshN, no read count.
func TestNoSettleReadsKeepsRefresh(t *testing.T) {
	cfg, r := roleGroupFixture()
	src := genOne(t, cfg, r)
	for _, notWant := range []string{"refreshN", "LoadUntilN", "reads :="} {
		if strings.Contains(src, notWant) {
			t.Errorf("unexpected %q without SettleReads", notWant)
		}
	}
	wantAll(t, src, "\tr.refresh(ctx, id, &plan, &resp.Diagnostics, reflected)\n")
}

func TestSettleReadsValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  func(*Resource)
		want string
	}{
		{"negative", func(r *Resource) { r.Attributes[2].SettleReads = -1 }, "SettleReads must not be negative"},
		{"not InUpdate", func(r *Resource) { r.Attributes[0].SettleReads = 4 }, "SettleReads requires InUpdate"},
	} {
		cfg, r := roleGroupFixture()
		c.mod(&r)
		if _, err := Generate(cfg, []Resource{r}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}
