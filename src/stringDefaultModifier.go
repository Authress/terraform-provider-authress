package authress

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
)

// StringDefaultModifier plans the value Authress applies server side when an Optional and Computed
// string attribute is not configured, so the plan never shows it as unknown. The schema `Default`
// field cannot be used for attributes inside set nested blocks.
type StringDefaultModifier struct {
	Default string
}

func (m StringDefaultModifier) Description(ctx context.Context) string {
	return fmt.Sprintf("If value is not configured, defaults to %s", m.Default)
}

func (m StringDefaultModifier) MarkdownDescription(ctx context.Context) string {
	return fmt.Sprintf("If value is not configured, defaults to `%s`", m.Default)
}

func (m StringDefaultModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() {
		return
	}
	if !req.PlanValue.IsUnknown() && !req.PlanValue.IsNull() {
		return
	}
	resp.PlanValue = TerraformType.StringValue(m.Default)
}

func stringDefault(defaultValue string) planmodifier.String {
	return StringDefaultModifier{Default: defaultValue}
}
