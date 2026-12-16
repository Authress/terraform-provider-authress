package authress

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
)

func TestStringDefault_PlansTheDefaultWhenNotConfigured(t *testing.T) {
	response := planmodifier.StringResponse{PlanValue: TerraformType.StringUnknown()}

	stringDefault("EdDSA").PlanModifyString(context.Background(), planmodifier.StringRequest{
		ConfigValue: TerraformType.StringNull(),
		PlanValue:   TerraformType.StringUnknown(),
	}, &response)

	assert.Equal(t, TerraformType.StringValue("EdDSA"), response.PlanValue)
}

func TestStringDefault_KeepsTheConfiguredValue(t *testing.T) {
	response := planmodifier.StringResponse{PlanValue: TerraformType.StringValue("RS512")}

	stringDefault("EdDSA").PlanModifyString(context.Background(), planmodifier.StringRequest{
		ConfigValue: TerraformType.StringValue("RS512"),
		PlanValue:   TerraformType.StringValue("RS512"),
	}, &response)

	assert.Equal(t, TerraformType.StringValue("RS512"), response.PlanValue)
}
