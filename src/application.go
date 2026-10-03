package authress

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	authress "github.com/authress/authress-sdk.go"
	"github.com/authress/authress-sdk.go/apis"
	"github.com/authress/authress-sdk.go/models"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &ApplicationInterfaceProvider{}
	_ resource.ResourceWithConfigure   = &ApplicationInterfaceProvider{}
	_ resource.ResourceWithImportState = &ApplicationInterfaceProvider{}
)

// NewApplicationResource is a helper function to simplify the provider implementation.
func NewApplicationResource() resource.Resource {
	return &ApplicationInterfaceProvider{}
}

// ApplicationInterfaceProvider is the resource implementation.
type ApplicationInterfaceProvider struct {
	sdk *authress.AuthressClient
}

/*******************************************/
/* Data stored in Terraform State and Plan */
/*******************************************/
type AuthressApplicationResource struct {
	// Remove after https://developer.hashicorp.com/terraform/plugin/framework/acctests#implement-id-attribute https://github.com/hashicorp/terraform-plugin-sdk/issues/1072
	LegacyID            TerraformType.String            `tfsdk:"id"`
	ApplicationID       TerraformType.String            `tfsdk:"application_id"`
	Name                TerraformType.String            `tfsdk:"name"`
	RedirectUrls        []TerraformType.String          `tfsdk:"redirect_urls"`
	Audiences           []TerraformType.String          `tfsdk:"audiences"`
	SessionType         TerraformType.String            `tfsdk:"session_type"`
	EnableAccessToToken TerraformType.Bool              `tfsdk:"enable_access_to_token"`
	IsActiveApplication TerraformType.Bool              `tfsdk:"is_active_application"`
	Tags                map[string]TerraformType.String `tfsdk:"tags"`
	LastUpdated         TerraformType.String            `tfsdk:"last_updated"`
	CreatedTime         TerraformType.String            `tfsdk:"created_time"`
}

/*******************************************/
/*******************************************/

// Metadata returns the data source type name.
func (r *ApplicationInterfaceProvider) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application"
}

// Schema defines the schema for the data source.
func (r *ApplicationInterfaceProvider) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description:         "Manages an Authress `Application`. Applications represent the login integrations users authenticate through. See Authress KB for more information.",
		MarkdownDescription: "Manages an Authress [Application](https://authress.io/knowledge-base/docs/category/applications). Applications represent the login integrations users authenticate through.",
		Attributes: map[string]schema.Attribute{
			"application_id": schema.StringAttribute{
				Description:   "Unique identifier for the application, can be specified on creation.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 64),
					stringvalidator.RegexMatches(
						regexp.MustCompile(`^app_[a-zA-Z0-9-._:@]+$`),
						"must begin with the prefix app_",
					),
				},
			},
			"id": schema.StringAttribute{
				Description: "Legacy Terraform property that is not actually used",
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "A helpful name for this application. The name displays in the Authress Management Portal",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(0, 64),
				},
			},
			"redirect_urls": schema.ListAttribute{
				Description: "A list of allowed redirect urls for the application.",
				Optional:    true,
				ElementType: TerraformType.StringType,
			},
			"audiences": schema.ListAttribute{
				Description: "A list of allowed audiences for the application.",
				Optional:    true,
				ElementType: TerraformType.StringType,
			},
			"session_type": schema.StringAttribute{
				Description: "The session configuration for the application.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("SINGLE_SESSION", "MULTI_SESSION"),
				},
			},
			"enable_access_to_token": schema.BoolAttribute{
				Description: "When set to true, Authress will generate an access token for the user when logging into the application. Read-only.",
				Computed:    true,
			},
			"is_active_application": schema.BoolAttribute{
				Description: "Specifies if the application is actively being used.",
				Computed:    true,
			},
			"tags": schema.MapAttribute{
				Description: "Arbitrary key-value tags associated with the application.",
				Optional:    true,
				ElementType: TerraformType.StringType,
			},
			"last_updated": schema.StringAttribute{
				Description: "Timestamp of the last Terraform update of the application.",
				Computed:    true,
			},
			"created_time": schema.StringAttribute{
				Description: "The timestamp when the application was created.",
				Computed:    true,
			},
		},
	}
}

// Configure adds the provider configured client to the data source.
func (r *ApplicationInterfaceProvider) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	r.sdk = req.ProviderData.(*authress.AuthressClient)
}

// Create creates the resource and sets the initial Terraform state.
func (r *ApplicationInterfaceProvider) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plannedAuthressApplicationResource AuthressApplicationResource
	diags := req.Plan.Get(ctx, &plannedAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, "Application.Create starting", map[string]any{"applicationId": plannedAuthressApplicationResource.ApplicationID.ValueString(), "name": plannedAuthressApplicationResource.Name.ValueString()})

	sdkApplication := MapTerraformApplicationToSdk(&plannedAuthressApplicationResource)
	applicationId := plannedAuthressApplicationResource.ApplicationID.ValueString()
	tflog.Debug(ctx, "Calling CreateApplication", map[string]any{"applicationId": applicationId, "name": sdkApplication.GetName()})
	returnedApplication, _, err := r.sdk.Applications.CreateApplication(ctx, sdkApplication)
	if err != nil {
		var clientErr *apis.ClientHttpError
		if errors.As(err, &clientErr) && clientErr.StatusCode() == 409 {
			tflog.Debug(ctx, "CreateApplication returned 409, attempting adoption", map[string]any{"applicationId": applicationId})
			// Resource already exists — attempt to adopt
			tflog.Debug(ctx, "Calling GetApplication for adoption", map[string]any{"applicationId": applicationId})
			existingApplication, _, getErr := r.sdk.Applications.GetApplication(ctx, applicationId)
			if getErr != nil {
				var adoptErr *apis.ClientHttpError
				statusCode := 0
				body := ""
				if errors.As(getErr, &adoptErr) {
					statusCode = adoptErr.StatusCode()
					body = string(adoptErr.Body())
				}
				tflog.Error(ctx, "GetApplication for adoption failed", map[string]any{"applicationId": applicationId, "status": statusCode, "body": body, "error": getErr.Error()})
				resp.Diagnostics.AddError("Failed to read existing application for adoption", getErr.Error())
				return
			}

			// Compare configurable fields
			mismatches := collectApplicationMismatches(&plannedAuthressApplicationResource, existingApplication)
			if mismatches != nil {
				tflog.Debug(ctx, "Application adoption failed due to mismatches", map[string]any{"applicationId": applicationId})
				resp.Diagnostics.AddError(
					"Cannot adopt existing application",
					formatMismatches("authress_application", applicationId, mismatches),
				)
				return
			}

			// Adopt: populate state from existing resource
			tflog.Debug(ctx, "Application adoption succeeded", map[string]any{"applicationId": applicationId})
			plannedAuthressApplicationResource = MapSdkApplicationToTerraform(existingApplication)
			plannedAuthressApplicationResource.LastUpdated = TerraformType.StringValue(time.Now().Format(time.RFC850))
			diags = resp.State.Set(ctx, plannedAuthressApplicationResource)
			resp.Diagnostics.Append(diags...)
			return
		}

		statusCode := 0
		body := ""
		if errors.As(err, &clientErr) {
			statusCode = clientErr.StatusCode()
			body = string(clientErr.Body())
		}
		tflog.Error(ctx, "CreateApplication failed", map[string]any{"applicationId": applicationId, "status": statusCode, "body": body, "error": err.Error()})
		resp.Diagnostics.AddError(
			"Authress API Response: Attempted to create application:",
			GetErrorWrapper("Could not create application, unexpected error: "+err.Error()),
		)
		return
	}

	tflog.Debug(ctx, "CreateApplication succeeded", map[string]any{"applicationId": returnedApplication.GetApplicationId(), "name": returnedApplication.GetName()})
	plannedAuthressApplicationResource = MapSdkApplicationToTerraform(returnedApplication)
	plannedAuthressApplicationResource.LastUpdated = TerraformType.StringValue(time.Now().Format(time.RFC850))

	diags = resp.State.Set(ctx, plannedAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
}

// Read refreshes the Terraform state with the latest data.
func (r *ApplicationInterfaceProvider) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var currentAuthressApplicationResource AuthressApplicationResource
	diags := req.State.Get(ctx, &currentAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	applicationId := currentAuthressApplicationResource.ApplicationID.ValueString()
	tflog.Debug(ctx, "Application.Read starting", map[string]any{"applicationId": applicationId})

	tflog.Debug(ctx, "Calling GetApplication", map[string]any{"applicationId": applicationId})
	returnedApplication, _, err := r.sdk.Applications.GetApplication(ctx, applicationId)
	if err != nil {
		var clientErr *apis.ClientHttpError
		if errors.As(err, &clientErr) && clientErr.StatusCode() == 404 {
			tflog.Debug(ctx, "GetApplication returned 404, removing from state", map[string]any{"applicationId": applicationId})
			resp.State.RemoveResource(ctx)
			return
		}
		statusCode := 0
		body := ""
		if errors.As(err, &clientErr) {
			statusCode = clientErr.StatusCode()
			body = string(clientErr.Body())
		}
		tflog.Error(ctx, "GetApplication failed", map[string]any{"applicationId": applicationId, "status": statusCode, "body": body, "error": err.Error()})
		resp.Diagnostics.AddError(
			"Authress API Response: Attempted to get application:",
			GetErrorWrapper("Could not read Authress application ID "+applicationId+": "+err.Error()),
		)
		return
	}

	tflog.Debug(ctx, "GetApplication succeeded", map[string]any{"applicationId": applicationId, "name": returnedApplication.GetName()})
	currentAuthressApplicationResource = MapSdkApplicationToTerraform(returnedApplication)
	diags = resp.State.Set(ctx, &currentAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
}

// Update updates the resource and sets the updated Terraform state on success.
func (r *ApplicationInterfaceProvider) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plannedAuthressApplicationResource AuthressApplicationResource
	diags := req.Plan.Get(ctx, &plannedAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	applicationId := plannedAuthressApplicationResource.ApplicationID.ValueString()
	tflog.Debug(ctx, "Application.Update starting", map[string]any{"applicationId": applicationId, "name": plannedAuthressApplicationResource.Name.ValueString()})

	sdkApplication := MapTerraformApplicationToSdk(&plannedAuthressApplicationResource)
	tflog.Debug(ctx, "Calling UpdateApplication", map[string]any{"applicationId": applicationId, "name": sdkApplication.GetName()})
	returnedApplication, _, err := r.sdk.Applications.UpdateApplication(ctx, applicationId, sdkApplication)
	if err != nil {
		var clientErr *apis.ClientHttpError
		statusCode := 0
		body := ""
		if errors.As(err, &clientErr) {
			statusCode = clientErr.StatusCode()
			body = string(clientErr.Body())
		}
		tflog.Error(ctx, "UpdateApplication failed", map[string]any{"applicationId": applicationId, "status": statusCode, "body": body, "error": err.Error()})
		resp.Diagnostics.AddError(
			"Authress API Response: Attempted to update application:",
			GetErrorWrapper("Could not update application, unexpected error: "+err.Error()),
		)
		return
	}

	tflog.Debug(ctx, "UpdateApplication succeeded", map[string]any{"applicationId": applicationId, "name": returnedApplication.GetName()})
	plannedAuthressApplicationResource = MapSdkApplicationToTerraform(returnedApplication)
	plannedAuthressApplicationResource.LastUpdated = TerraformType.StringValue(time.Now().Format(time.RFC850))

	diags = resp.State.Set(ctx, plannedAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
}

// Delete deletes the resource and removes the Terraform state on success.
func (r *ApplicationInterfaceProvider) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var currentAuthressApplicationResource AuthressApplicationResource
	diags := req.State.Get(ctx, &currentAuthressApplicationResource)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	applicationId := currentAuthressApplicationResource.ApplicationID.ValueString()
	tflog.Debug(ctx, "Application.Delete starting", map[string]any{"applicationId": applicationId})

	tflog.Debug(ctx, "Calling DeleteApplication", map[string]any{"applicationId": applicationId})
	_, err := r.sdk.Applications.DeleteApplication(ctx, applicationId)
	if err != nil {
		var clientErr *apis.ClientHttpError
		statusCode := 0
		body := ""
		if errors.As(err, &clientErr) {
			statusCode = clientErr.StatusCode()
			body = string(clientErr.Body())
		}
		tflog.Error(ctx, "DeleteApplication failed", map[string]any{"applicationId": applicationId, "status": statusCode, "body": body, "error": err.Error()})
		resp.Diagnostics.AddError(
			"Authress API Response: Attempted to delete application:",
			GetErrorWrapper("Could not delete application, unexpected error: "+err.Error()),
		)
		return
	}

	tflog.Debug(ctx, "DeleteApplication succeeded", map[string]any{"applicationId": applicationId})
}

func (r *ApplicationInterfaceProvider) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("application_id"), req, resp)
}

func MapSdkApplicationToTerraform(sdkApplication *models.Application) AuthressApplicationResource {
	applicationId := sdkApplication.GetApplicationId()

	terraformApplication := AuthressApplicationResource{
		ApplicationID:       TerraformType.StringValue(applicationId),
		LegacyID:            TerraformType.StringValue(applicationId),
		EnableAccessToToken: TerraformType.BoolValue(sdkApplication.GetEnableAccessToToken()),
		IsActiveApplication: TerraformType.BoolValue(sdkApplication.GetIsActiveApplication()),
		CreatedTime:         TerraformType.StringValue(sdkApplication.GetCreatedTime().Format(time.RFC3339)),
	}

	if sdkApplication.HasName() {
		terraformApplication.Name = TerraformType.StringValue(sdkApplication.GetName())
	} else {
		terraformApplication.Name = TerraformType.StringNull()
	}

	if sdkApplication.HasSessionType() {
		terraformApplication.SessionType = TerraformType.StringValue(sdkApplication.GetSessionType())
	} else {
		terraformApplication.SessionType = TerraformType.StringNull()
	}

	if len(sdkApplication.RedirectUrls) > 0 {
		terraformApplication.RedirectUrls = make([]TerraformType.String, 0, len(sdkApplication.RedirectUrls))
		for _, u := range sdkApplication.RedirectUrls {
			terraformApplication.RedirectUrls = append(terraformApplication.RedirectUrls, TerraformType.StringValue(u))
		}
	}

	if len(sdkApplication.Audiences) > 0 {
		terraformApplication.Audiences = make([]TerraformType.String, 0, len(sdkApplication.Audiences))
		for _, a := range sdkApplication.Audiences {
			terraformApplication.Audiences = append(terraformApplication.Audiences, TerraformType.StringValue(a))
		}
	}

	if len(sdkApplication.Tags) > 0 {
		terraformApplication.Tags = make(map[string]TerraformType.String, len(sdkApplication.Tags))
		for k, v := range sdkApplication.Tags {
			terraformApplication.Tags[k] = TerraformType.StringValue(v)
		}
	}

	return terraformApplication
}

func MapTerraformApplicationToSdk(terraformApplication *AuthressApplicationResource) *models.ApplicationRequest {
	sdkApplication := &models.ApplicationRequest{}

	if !terraformApplication.Name.IsNull() && !terraformApplication.Name.IsUnknown() {
		sdkApplication.SetName(terraformApplication.Name.ValueString())
	}

	if terraformApplication.RedirectUrls != nil {
		redirectUrls := make([]string, 0, len(terraformApplication.RedirectUrls))
		for _, u := range terraformApplication.RedirectUrls {
			redirectUrls = append(redirectUrls, u.ValueString())
		}
		sdkApplication.SetRedirectUrls(redirectUrls)
	}

	if terraformApplication.Audiences != nil {
		audiences := make([]string, 0, len(terraformApplication.Audiences))
		for _, a := range terraformApplication.Audiences {
			audiences = append(audiences, a.ValueString())
		}
		sdkApplication.SetAudiences(audiences)
	}

	if !terraformApplication.SessionType.IsNull() && !terraformApplication.SessionType.IsUnknown() {
		sdkApplication.SetSessionType(terraformApplication.SessionType.ValueString())
	}

	if terraformApplication.Tags != nil {
		tags := make(map[string]string, len(terraformApplication.Tags))
		for k, v := range terraformApplication.Tags {
			tags[k] = v.ValueString()
		}
		sdkApplication.SetTags(tags)
	}

	return sdkApplication
}

func collectApplicationMismatches(planned *AuthressApplicationResource, existing *models.Application) []FieldMismatch {
	checks := []*FieldMismatch{
		compareField("name", planned.Name.ValueString(), existing.GetName()),
		compareField("session_type", planned.SessionType.ValueString(), existing.GetSessionType()),
	}

	checks = append(checks, compareStringSlice("redirect_urls", planned.RedirectUrls, existing.GetRedirectUrls())...)
	checks = append(checks, compareStringSlice("audiences", planned.Audiences, existing.GetAudiences())...)

	if planned.Tags != nil {
		existingTags := existing.GetTags()
		for k, v := range planned.Tags {
			actual, ok := existingTags[k]
			if !ok {
				checks = append(checks, &FieldMismatch{Field: "tags[" + k + "]", Expected: v.ValueString(), Actual: "(missing)"})
			} else if v.ValueString() != actual {
				checks = append(checks, &FieldMismatch{Field: "tags[" + k + "]", Expected: v.ValueString(), Actual: actual})
			}
		}
		for k, v := range existingTags {
			if _, ok := planned.Tags[k]; !ok {
				checks = append(checks, &FieldMismatch{Field: "tags[" + k + "]", Expected: "(missing)", Actual: v})
			}
		}
	}

	return collectMismatches(checks...)
}

func compareStringSlice(field string, planned []TerraformType.String, existing []string) []*FieldMismatch {
	if planned == nil {
		return nil
	}
	plannedValues := make([]string, 0, len(planned))
	for _, p := range planned {
		plannedValues = append(plannedValues, p.ValueString())
	}

	var mismatches []*FieldMismatch
	for i, expected := range plannedValues {
		if i >= len(existing) {
			mismatches = append(mismatches, &FieldMismatch{Field: field + "[" + strconv.Itoa(i) + "]", Expected: expected, Actual: "(missing)"})
			continue
		}
		if existing[i] != expected {
			mismatches = append(mismatches, &FieldMismatch{Field: field + "[" + strconv.Itoa(i) + "]", Expected: expected, Actual: existing[i]})
		}
	}
	for i := len(plannedValues); i < len(existing); i++ {
		mismatches = append(mismatches, &FieldMismatch{Field: field + "[" + strconv.Itoa(i) + "]", Expected: "(missing)", Actual: existing[i]})
	}
	return mismatches
}
