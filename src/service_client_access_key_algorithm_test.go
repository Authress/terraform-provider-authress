package authress

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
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

// Every key is registered as ML-DSA-44. The provider never inspects the key, Authress decides whether the public key it is given is accepted.
var publicKeysSentAsMlDsa44 = []struct {
	name      string
	publicKey string
}{
	{"an Ed25519 key", ed25519SpkiBase64},
	{"an RSA 4096 key", rsa4096SpkiBase64},
	{"a value that is not a public key", "not-a-public-key"},
}

func TestAccessKeyBlock_HasNoAlgorithmAttributeBecauseEveryKeyIsRegisteredAsMlDsa44(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	_, schemaResponse := newServiceClientResourceUnderTest(t, server)

	accessKeyAttributes := schemaResponse.Schema.GetBlocks()["access_key"].GetNestedObject().GetAttributes()

	assert.NotContains(t, accessKeyAttributes, "algorithm")
}

func TestCreateServiceClientAccessKey_AlwaysSendsTheMlDsa44AlgorithmWithThePublicKeyAsGiven(t *testing.T) {
	for _, testCase := range publicKeysSentAsMlDsa44 {
		t.Run(testCase.name, func(t *testing.T) {
			server, calls := newServerReturningAccessKey(`{"keyId": "key-created", "algorithm": "ML-DSA-44"}`)
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

			serviceClientResource.Create(context.Background(), resource.CreateRequest{
				Plan: planOf(t, schemaResponse, plannedClientWithKeys(testCase.publicKey)),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			keyRequests := callsMatching(*calls, "POST", "/access-keys")
			require.Len(t, keyRequests, 1)
			assert.JSONEq(t, `{"publicKey":"`+testCase.publicKey+`","algorithm":"ML-DSA-44"}`, keyRequests[0].Body)
			created := stateValueOf(t, response.State)
			require.Len(t, created.AccessKeys, 1)
			assert.Equal(t, "key-created", created.AccessKeys[0].KeyId.ValueString())
		})
	}
}

func TestUpdateServiceClientAccessKey_NewKeyAlwaysSendsTheMlDsa44AlgorithmWithThePublicKeyAsGiven(t *testing.T) {
	for _, testCase := range publicKeysSentAsMlDsa44 {
		t.Run(testCase.name, func(t *testing.T) {
			server, calls := newServerReturningAccessKey(`{"keyId": "key-created", "algorithm": "ML-DSA-44"}`)
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys())}

			serviceClientResource.Update(context.Background(), resource.UpdateRequest{
				Plan:  planOf(t, schemaResponse, plannedClientWithKeys(testCase.publicKey)),
				State: stateOf(t, schemaResponse, storedClientWithKeys()),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			created := callsMatching(*calls, "POST", "/access-keys")
			require.Len(t, created, 1)
			assert.JSONEq(t, `{"publicKey":"`+testCase.publicKey+`","algorithm":"ML-DSA-44"}`, created[0].Body)
		})
	}
}

func TestUpdateServiceClientAccessKey_ExistingKeyIsNotRecreatedWhenNothingAboutItChanged(t *testing.T) {
	server, calls := newServerReturningAccessKey(`{"keyId": "key-created"}`)
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	existingKey := storedKey(ed25519SpkiBase64, "key-ed25519")
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(existingKey))}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, plannedClientWithKeys(ed25519SpkiBase64)),
		State: stateOf(t, schemaResponse, storedClientWithKeys(existingKey)),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	assert.Empty(t, callsMatching(*calls, "POST", "/access-keys"))
	assert.Empty(t, callsMatching(*calls, "DELETE", "/access-keys/"))
	updated := stateValueOf(t, response.State)
	require.Len(t, updated.AccessKeys, 1)
	assert.Equal(t, "key-ed25519", updated.AccessKeys[0].KeyId.ValueString())
}
