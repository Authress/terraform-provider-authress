package authress

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/authress/authress-sdk.go/models"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newServerReturningAccessKey(accessKeyResponseJSON string) (*httptest.Server, *[]recordedCall) {
	calls := &[]recordedCall{}
	clientJSON := `{"clientId": "sc_test_client", "name": "Test Service Client", "createdTime": "2024-01-15T12:00:00Z", "options": {"grantUserPermissionsAccess": false, "grantTokenGeneration": false}, "verificationKeys": []}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*calls = append(*calls, recordedCall{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/clients":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(clientJSON))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/access-keys"):
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(accessKeyResponseJSON))
		case r.Method == "PUT" || r.Method == "GET":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(clientJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return server, calls
}

func plannedClientWithKeyAlgorithm(publicKey string, algorithm string) AuthressServiceClientResource {
	planned := plannedClientWithKeys(publicKey)
	planned.AccessKeys[0].Algorithm = TerraformType.StringValue(algorithm)
	return planned
}

func TestAccessKeyAlgorithmSchema_IsOptionalAndComputedWithAnEdDsaDefault(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	_, schemaResponse := newServiceClientResourceUnderTest(t, server)

	accessKeyBlock := schemaResponse.Schema.Blocks["access_key"].(schema.SetNestedBlock)
	algorithm := accessKeyBlock.NestedObject.Attributes["algorithm"].(schema.StringAttribute)

	assert.True(t, algorithm.Optional)
	assert.True(t, algorithm.Computed)
	assert.False(t, algorithm.Required)
	assert.Equal(t, []planmodifier.String{stringDefault("EdDSA")}, algorithm.PlanModifiers)
}

func TestCreateServiceClientAccessKey_SendsThePlannedAlgorithmAndStoresTheReturnedOne(t *testing.T) {
	testCases := []struct {
		name      string
		publicKey string
		algorithm string
	}{
		{"defaulted EdDSA for an Ed25519 key", ed25519SpkiBase64, "EdDSA"},
		{"configured RS512 for an RSA key", rsa4096SpkiBase64, "RS512"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			server, calls := newServerReturningAccessKey(`{"keyId": "key-created", "algorithm": "` + testCase.algorithm + `"}`)
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

			serviceClientResource.Create(context.Background(), resource.CreateRequest{
				Plan: planOf(t, schemaResponse, plannedClientWithKeyAlgorithm(testCase.publicKey, testCase.algorithm)),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			keyRequests := callsMatching(*calls, "POST", "/access-keys")
			require.Len(t, keyRequests, 1)
			assert.JSONEq(t, `{"publicKey":"`+testCase.publicKey+`","algorithm":"`+testCase.algorithm+`"}`, keyRequests[0].Body)
			created := stateValueOf(t, response.State)
			require.Len(t, created.AccessKeys, 1)
			assert.Equal(t, testCase.algorithm, created.AccessKeys[0].Algorithm.ValueString())
		})
	}
}

func TestCreateServiceClientAccessKey_KeepsThePlannedAlgorithmWhenTheResponseHasNone(t *testing.T) {
	server, _ := newServerReturningAccessKey(`{"keyId": "key-created"}`)
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

	serviceClientResource.Create(context.Background(), resource.CreateRequest{
		Plan: planOf(t, schemaResponse, plannedClientWithKeyAlgorithm(ed25519SpkiBase64, "EdDSA")),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	assert.Equal(t, "EdDSA", stateValueOf(t, response.State).AccessKeys[0].Algorithm.ValueString())
}

func TestUpdateServiceClientAccessKey_ExistingKeyWithoutAlgorithmInStateTakesThePlannedDefaultWithoutRecreatingIt(t *testing.T) {
	server, calls := newServerReturningAccessKey(`{"keyId": "key-created"}`)
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	keyStoredBeforeAlgorithmExisted := storedKey(ed25519SpkiBase64, "key-ed25519")
	planned := plannedClientWithKeyAlgorithm(ed25519SpkiBase64, "EdDSA")
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(keyStoredBeforeAlgorithmExisted))}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, planned),
		State: stateOf(t, schemaResponse, storedClientWithKeys(keyStoredBeforeAlgorithmExisted)),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	assert.Empty(t, callsMatching(*calls, "POST", "/access-keys"))
	assert.Empty(t, callsMatching(*calls, "DELETE", "/access-keys/"))
	updated := stateValueOf(t, response.State)
	require.Len(t, updated.AccessKeys, 1)
	assert.Equal(t, "key-ed25519", updated.AccessKeys[0].KeyId.ValueString())
	assert.Equal(t, "EdDSA", updated.AccessKeys[0].Algorithm.ValueString())
}

func TestUpdateServiceClientAccessKey_NewKeySendsThePlannedAlgorithmAndStoresTheReturnedOne(t *testing.T) {
	server, calls := newServerReturningAccessKey(`{"keyId": "key-created", "algorithm": "RS512"}`)
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys())}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, plannedClientWithKeyAlgorithm(rsa4096SpkiBase64, "RS512")),
		State: stateOf(t, schemaResponse, storedClientWithKeys()),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	created := callsMatching(*calls, "POST", "/access-keys")
	require.Len(t, created, 1)
	assert.JSONEq(t, `{"publicKey":"`+rsa4096SpkiBase64+`","algorithm":"RS512"}`, created[0].Body)
	assert.Equal(t, "RS512", stateValueOf(t, response.State).AccessKeys[0].Algorithm.ValueString())
}

func TestMapSdkServiceClientToTerraform_ReadsTheAccessKeyAlgorithm(t *testing.T) {
	withAlgorithm := models.NewClientAccessKey()
	withAlgorithm.SetKeyId("key-001")
	withAlgorithm.SetPublicKey(ed25519SpkiBase64)
	withAlgorithm.SetAlgorithm("EdDSA")
	withoutAlgorithm := models.NewClientAccessKey()
	withoutAlgorithm.SetKeyId("key-002")
	withoutAlgorithm.SetPublicKey(rsa4096SpkiBase64)
	sdkClient := &models.Client{ClientId: "sc_test_client"}
	sdkClient.SetVerificationKeys([]models.ClientAccessKey{*withAlgorithm, *withoutAlgorithm})

	result := mapSdkServiceClientToTerraform(sdkClient)

	require.Len(t, result.AccessKeys, 2)
	assert.Equal(t, TerraformType.StringValue("EdDSA"), result.AccessKeys[0].Algorithm)
	assert.True(t, result.AccessKeys[1].Algorithm.IsNull())
}
