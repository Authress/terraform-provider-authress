package authress

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/authress/authress-sdk.go/apis"
	"github.com/authress/authress-sdk.go/models"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testApplicationJSON = `{
	"applicationId": "app_test",
	"name": "Test Application",
	"redirectUrls": ["https://app.example.com"],
	"audiences": ["https://api.example.com"],
	"sessionType": "MULTI_SESSION",
	"enableAccessToToken": true,
	"createdTime": "2024-01-01T00:00:00Z",
	"lastUpdated": "2024-01-02T00:00:00Z",
	"isActiveApplication": false,
	"tags": {"env": "test"}
}`

func TestMapSdkApplicationToTerraform(t *testing.T) {
	createdTime, _ := time.Parse(time.RFC3339, "2024-01-01T00:00:00Z")
	lastUpdated, _ := time.Parse(time.RFC3339, "2024-01-02T00:00:00Z")
	sdkApplication := models.NewApplication("app_test", createdTime, lastUpdated)
	sdkApplication.SetName("Test Application")
	sdkApplication.SetRedirectUrls([]string{"https://app.example.com"})
	sdkApplication.SetAudiences([]string{"https://api.example.com"})
	sdkApplication.SetSessionType("MULTI_SESSION")
	sdkApplication.SetEnableAccessToToken(true)
	sdkApplication.SetIsActiveApplication(false)
	sdkApplication.SetTags(map[string]string{"env": "test"})

	result := MapSdkApplicationToTerraform(sdkApplication)

	assert.Equal(t, "app_test", result.ApplicationID.ValueString())
	assert.Equal(t, "app_test", result.LegacyID.ValueString())
	assert.Equal(t, "Test Application", result.Name.ValueString())
	assert.Equal(t, "MULTI_SESSION", result.SessionType.ValueString())
	assert.True(t, result.EnableAccessToToken.ValueBool())
	assert.False(t, result.IsActiveApplication.ValueBool())
	require.Len(t, result.RedirectUrls, 1)
	assert.Equal(t, "https://app.example.com", result.RedirectUrls[0].ValueString())
	require.Len(t, result.Audiences, 1)
	assert.Equal(t, "https://api.example.com", result.Audiences[0].ValueString())
	require.Len(t, result.Tags, 1)
	assert.Equal(t, "test", result.Tags["env"].ValueString())
}

func TestMapTerraformApplicationToSdk(t *testing.T) {
	terraformApplication := &AuthressApplicationResource{
		ApplicationID: TerraformType.StringValue("app_test"),
		Name:          TerraformType.StringValue("Test Application"),
		RedirectUrls:  []TerraformType.String{TerraformType.StringValue("https://app.example.com")},
		Audiences:     []TerraformType.String{TerraformType.StringValue("https://api.example.com")},
		SessionType:   TerraformType.StringValue("MULTI_SESSION"),
		Tags:          map[string]TerraformType.String{"env": TerraformType.StringValue("test")},
	}

	result := MapTerraformApplicationToSdk(terraformApplication)

	assert.Equal(t, "Test Application", result.GetName())
	require.Len(t, result.GetRedirectUrls(), 1)
	assert.Equal(t, "https://app.example.com", result.GetRedirectUrls()[0])
	require.Len(t, result.GetAudiences(), 1)
	assert.Equal(t, "https://api.example.com", result.GetAudiences()[0])
	assert.Equal(t, "MULTI_SESSION", result.GetSessionType())
	assert.Equal(t, "test", result.GetTags()["env"])
}

func TestCreateApplication_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/applications":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(testApplicationJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	application := models.NewApplicationRequest("Test Application", []string{"https://app.example.com"})

	result, resp, err := client.Applications.CreateApplication(ctx, application)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "app_test", result.GetApplicationId())
	assert.Equal(t, "Test Application", result.GetName())
}

func TestGetApplication_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/applications/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(testApplicationJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	result, resp, err := client.Applications.GetApplication(ctx, "app_test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "app_test", result.GetApplicationId())
	assert.Equal(t, "Test Application", result.GetName())
}

func TestUpdateApplication_Success(t *testing.T) {
	updatedJSON := `{
		"applicationId": "app_test",
		"name": "Updated Application",
		"redirectUrls": ["https://updated.example.com"],
		"audiences": ["https://api.example.com"],
		"sessionType": "SINGLE_SESSION",
		"enableAccessToToken": true,
		"createdTime": "2024-01-01T00:00:00Z",
		"lastUpdated": "2024-01-03T00:00:00Z",
		"isActiveApplication": false,
		"tags": {"env": "test"}
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/v1/applications/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(updatedJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	application := models.NewApplicationRequest("Updated Application", []string{"https://updated.example.com"})

	result, resp, err := client.Applications.UpdateApplication(ctx, "app_test", application)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "Updated Application", result.GetName())
}

func TestDeleteApplication_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/v1/applications/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	resp, err := client.Applications.DeleteApplication(ctx, "app_test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestGetApplication_404_ReturnsClientHttpError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/applications/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"errorCode": "not_found"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	result, _, err := client.Applications.GetApplication(ctx, "app_nonexistent")
	assert.Nil(t, result)
	require.Error(t, err)

	var clientErr *apis.ClientHttpError
	require.True(t, errors.As(err, &clientErr))
	assert.Equal(t, 404, clientErr.StatusCode())
}

func TestCreateApplication_409_AdoptFlow(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/applications":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"errorCode": "conflict"}`))
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/applications/"):
			callCount++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(testApplicationJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server)
	ctx := context.Background()

	application := models.NewApplicationRequest("Test Application", []string{"https://app.example.com"})

	// Create returns 409 (conflict)
	_, _, err := client.Applications.CreateApplication(ctx, application)
	require.Error(t, err)

	var clientErr *apis.ClientHttpError
	require.True(t, errors.As(err, &clientErr))
	assert.Equal(t, 409, clientErr.StatusCode())

	// Follow-up GET succeeds (simulating the adopt flow)
	result, _, getErr := client.Applications.GetApplication(ctx, "app_test")
	require.NoError(t, getErr)
	assert.Equal(t, "app_test", result.GetApplicationId())
	assert.Equal(t, 1, callCount)

	// Verify the adopted application maps correctly to Terraform state
	tfApplication := MapSdkApplicationToTerraform(result)
	assert.Equal(t, "app_test", tfApplication.ApplicationID.ValueString())
	assert.Equal(t, "Test Application", tfApplication.Name.ValueString())
}

func TestApplicationSchema_ApplicationIdIsComputedOnly(t *testing.T) {
	ctx := context.Background()
	provider := &ApplicationInterfaceProvider{}

	resp := &resource.SchemaResponse{}
	provider.Schema(ctx, resource.SchemaRequest{}, resp)

	attr, ok := resp.Schema.Attributes["application_id"]
	require.True(t, ok)

	stringAttr, ok := attr.(schema.StringAttribute)
	require.True(t, ok)

	// Authress assigns the id server-side; a config that never sets application_id
	// must be valid, so the attribute is computed-only and never required/optional.
	assert.True(t, stringAttr.Computed)
	assert.False(t, stringAttr.Required)
	assert.False(t, stringAttr.Optional)
}

func TestApplicationSchema_ApplicationIdPopulatedFromApiResponse(t *testing.T) {
	createdTime, _ := time.Parse(time.RFC3339, "2024-01-01T00:00:00Z")
	lastUpdated, _ := time.Parse(time.RFC3339, "2024-01-02T00:00:00Z")
	sdkApplication := models.NewApplication("app_server_generated", createdTime, lastUpdated)

	result := MapSdkApplicationToTerraform(sdkApplication)

	assert.Equal(t, "app_server_generated", result.ApplicationID.ValueString())
}
