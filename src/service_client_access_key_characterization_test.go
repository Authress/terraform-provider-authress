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
	TerraformType "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ed25519SpkiBase64 = "MCowBQYDK2VwAyEAiwxyvglCHMqS8r15pz0w7jbBm53WkYWOh6IeZKz8qx0="

	rsa2048SpkiBase64 = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAtZmF9GlNvJTzgSWpJBWF3XZ5rGIaGRkwbhbZmK4/VxCZjLm8tt6R3SJOApY3uD8WZfFrsFvs7tms2z5T6oUCcBFCcqU+rZaBkghH7TT9V6VfzHJzM5cthr5gCFxcvXii/Z0Ja7JP1dw7sewScJYuWdB8iwpgPHGuvLLsth7yeLUSgTZDqy8cU+LSSeEQpK4pSLGfShjnPUoMJlfhv6KuoTQwL4kWvrxNFIyyFQa5sNZN2VrXzywbiw5COnFNVvu7U2R9fbaKgWY8DLHT5G+0LD3XDPiPAsEGoZLFYETzXMZxd4Ni0zPtjqX4b2PU1Pqq6HOTGq0uDA9xL9H9bH4wBQIDAQAB"

	rsa4096SpkiBase64 = "MIICIjANBgkqhkiG9w0BAQEFAAOCAg8AMIICCgKCAgEAuqaheMaXsHJWrf1CsyRVeweNrYcjy4RG4Hp6KDWruk/zHAVWtCYTksc2tIcFJLgzXA2esCGAb/AhYXQjPsDsEaPQ5teVCqA5F4rqn8skgsV3Br9rv+CB0HcTagUhJp8yYJ25oyKYqobp9ZwGwZJXmQS6CdEqE2b78GLPju+kyJBRXlB/OGz6vIBklb2dmPn7x1GC0sM74IbGw1nsV/9QyrIX8EjTkZNZsS1sg8Om6le5/cRyMlChclmhAsbki5tg1A5mk5UVPI2xevXC9d+ajrU6SNZBdfk1h61N9ItEGjHQIQ5z9v6+WWDSh0GfpvXyvtKbnGr+e1txtPlXogz3OWR+nuxrODzZ5io/3JjIvEIrVjdW6SOQPrq/lC8uqBlIunwqjo7QOObhkxaq5lbNk8G4JsiZT7+6uuk30dek5pfCBTgxD4NJsuZyrPAL7mTEAfP/HAJZwqQc4+CQo2Yi53aIKyIn7q7jiXhTxq9eX7OQyLec9ur70eTgZtuE1LZW1PZCxpf9iLl8+/uGrVOxCNAW+MuKC/ThQAO6UKzym8DzZGDTCFv08XR3VXCxMMBImJbgAQuHbrItECYmZhMotVKaUybX1xLC3l3gbMuO4xlL7Jta1OU8C6XIV5CAEoSU3i/zCspCEJnPovJIE+hkF7BdCXya0obye/LjE0FxuV8CAwEAAQ=="
)

var publicKeysOfDifferentTypesAndSizes = []struct {
	name           string
	publicKey      string
	expectedLength int
}{
	{"Ed25519 SPKI", ed25519SpkiBase64, 60},
	{"RSA 2048 SPKI", rsa2048SpkiBase64, 392},
	{"RSA 4096 SPKI", rsa4096SpkiBase64, 736},
}

type recordedCall struct {
	Method string
	Path   string
	Body   string
}

type serviceClientServerOptions struct {
	verificationKeysJSON string
}

func newRecordingServiceClientServer(options serviceClientServerOptions) (*httptest.Server, *[]recordedCall) {
	calls := &[]recordedCall{}
	verificationKeys := options.verificationKeysJSON
	if verificationKeys == "" {
		verificationKeys = "[]"
	}
	clientJSON := `{
		"clientId": "sc_test_client",
		"name": "Test Service Client",
		"createdTime": "2024-01-15T12:00:00Z",
		"options": {"grantUserPermissionsAccess": false, "grantTokenGeneration": false},
		"verificationKeys": ` + verificationKeys + `
	}`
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
			w.Write([]byte(`{"keyId": "key-created"}`))
		case r.Method == "DELETE" && strings.Contains(r.URL.Path, "/access-keys/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "PUT" || r.Method == "GET":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(clientJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return server, calls
}

func callsMatching(calls []recordedCall, method string, pathContains string) []recordedCall {
	matching := []recordedCall{}
	for _, call := range calls {
		if call.Method == method && strings.Contains(call.Path, pathContains) {
			matching = append(matching, call)
		}
	}
	return matching
}

func newServiceClientResourceUnderTest(t *testing.T, server *httptest.Server) (*ServiceClientInterfaceProvider, resource.SchemaResponse) {
	t.Helper()
	serviceClientResource := &ServiceClientInterfaceProvider{}
	serviceClientResource.Configure(context.Background(), resource.ConfigureRequest{ProviderData: newTestClient(server)}, &resource.ConfigureResponse{})
	schemaResponse := resource.SchemaResponse{}
	serviceClientResource.Schema(context.Background(), resource.SchemaRequest{}, &schemaResponse)
	return serviceClientResource, schemaResponse
}

func nullObjectOf(schemaResponse resource.SchemaResponse) tftypes.Value {
	return tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(context.Background()), nil)
}

func planOf(t *testing.T, schemaResponse resource.SchemaResponse, value AuthressServiceClientResource) tfsdk.Plan {
	t.Helper()
	plan := tfsdk.Plan{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}
	require.False(t, plan.Set(context.Background(), value).HasError())
	return plan
}

func stateOf(t *testing.T, schemaResponse resource.SchemaResponse, value AuthressServiceClientResource) tfsdk.State {
	t.Helper()
	state := tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}
	require.False(t, state.Set(context.Background(), value).HasError())
	return state
}

func stateValueOf(t *testing.T, state tfsdk.State) AuthressServiceClientResource {
	t.Helper()
	var value AuthressServiceClientResource
	require.False(t, state.Get(context.Background(), &value).HasError())
	return value
}

func plannedClientWithKeys(publicKeys ...string) AuthressServiceClientResource {
	accessKeys := []ServiceClientAccessKeyResource{}
	for _, publicKey := range publicKeys {
		accessKeys = append(accessKeys, ServiceClientAccessKeyResource{
			PublicKey: TerraformType.StringValue(publicKey),
			KeyId:     TerraformType.StringUnknown(),
		})
	}
	return AuthressServiceClientResource{
		ClientId:    TerraformType.StringUnknown(),
		Name:        TerraformType.StringValue("Test Service Client"),
		CreatedTime: TerraformType.StringUnknown(),
		AccessKeys:  accessKeys,
	}
}

func storedClientWithKeys(keys ...ServiceClientAccessKeyResource) AuthressServiceClientResource {
	return AuthressServiceClientResource{
		ClientId:    TerraformType.StringValue("sc_test_client"),
		Name:        TerraformType.StringValue("Test Service Client"),
		CreatedTime: TerraformType.StringValue("2024-01-15T12:00:00Z"),
		Options: &ServiceClientOptionsResource{
			GrantUserPermissionsAccess: TerraformType.BoolValue(false),
			GrantTokenGeneration:       TerraformType.BoolValue(false),
		},
		Statements: []AccessRecordStatementResource{},
		AccessKeys: keys,
	}
}

func storedKey(publicKey string, keyId string) ServiceClientAccessKeyResource {
	return ServiceClientAccessKeyResource{
		PublicKey: TerraformType.StringValue(publicKey),
		KeyId:     TerraformType.StringValue(keyId),
	}
}

func TestPublicKeyFixturesHaveTheDocumentedBase64Lengths(t *testing.T) {
	for _, testCase := range publicKeysOfDifferentTypesAndSizes {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expectedLength, len(testCase.publicKey))
		})
	}
}

func TestCreateServiceClientAccessKey_SendsPublicKeyVerbatimWithTheMlDsa44Algorithm(t *testing.T) {
	for _, testCase := range publicKeysOfDifferentTypesAndSizes {
		t.Run(testCase.name, func(t *testing.T) {
			server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

			serviceClientResource.Create(context.Background(), resource.CreateRequest{
				Plan: planOf(t, schemaResponse, plannedClientWithKeys(testCase.publicKey)),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			keyRequests := callsMatching(*calls, "POST", "/access-keys")
			require.Len(t, keyRequests, 1)
			assert.Equal(t, "/v1/clients/sc_test_client/access-keys", keyRequests[0].Path)
			assert.JSONEq(t, `{"publicKey":"`+testCase.publicKey+`","algorithm":"ML-DSA-44"}`, keyRequests[0].Body)
		})
	}
}

func TestCreateServiceClientAccessKey_StateKeepsConfiguredPublicKeyAndReturnedKeyId(t *testing.T) {
	for _, testCase := range publicKeysOfDifferentTypesAndSizes {
		t.Run(testCase.name, func(t *testing.T) {
			server, _ := newRecordingServiceClientServer(serviceClientServerOptions{})
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

			serviceClientResource.Create(context.Background(), resource.CreateRequest{
				Plan: planOf(t, schemaResponse, plannedClientWithKeys(testCase.publicKey)),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			created := stateValueOf(t, response.State)
			require.Len(t, created.AccessKeys, 1)
			assert.Equal(t, testCase.publicKey, created.AccessKeys[0].PublicKey.ValueString())
			assert.Equal(t, "key-created", created.AccessKeys[0].KeyId.ValueString())
		})
	}
}

func TestCreateServiceClientAccessKey_AppliesNoLengthLimitToPublicKey(t *testing.T) {
	longerThanServerPreviouslyAllowed := strings.Repeat("A", 2048)
	server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.CreateResponse{State: tfsdk.State{Schema: schemaResponse.Schema, Raw: nullObjectOf(schemaResponse)}}

	serviceClientResource.Create(context.Background(), resource.CreateRequest{
		Plan: planOf(t, schemaResponse, plannedClientWithKeys(longerThanServerPreviouslyAllowed)),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	keyRequests := callsMatching(*calls, "POST", "/access-keys")
	require.Len(t, keyRequests, 1)
	assert.JSONEq(t, `{"publicKey":"`+longerThanServerPreviouslyAllowed+`","algorithm":"ML-DSA-44"}`, keyRequests[0].Body)
}

func TestReadServiceClientAccessKey_StateKeepsConfiguredPublicKeyWhenApiReturnsDifferentRepresentation(t *testing.T) {
	apiKeys := `[{"keyId": "key-1", "publicKey": "NormalizedByServer"}]`
	server, _ := newRecordingServiceClientServer(serviceClientServerOptions{verificationKeysJSON: apiKeys})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.ReadResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(rsa4096SpkiBase64, "key-1")))}

	serviceClientResource.Read(context.Background(), resource.ReadRequest{
		State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(rsa4096SpkiBase64, "key-1"))),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	read := stateValueOf(t, response.State)
	require.Len(t, read.AccessKeys, 1)
	assert.Equal(t, rsa4096SpkiBase64, read.AccessKeys[0].PublicKey.ValueString())
	assert.Equal(t, "key-1", read.AccessKeys[0].KeyId.ValueString())
}

func TestReadServiceClientAccessKey_RecoversEmptyKeyIdByExactPublicKeyMatch(t *testing.T) {
	for _, testCase := range publicKeysOfDifferentTypesAndSizes {
		t.Run(testCase.name, func(t *testing.T) {
			apiKeys := `[{"keyId": "key-recovered", "publicKey": "` + testCase.publicKey + `"}]`
			server, _ := newRecordingServiceClientServer(serviceClientServerOptions{verificationKeysJSON: apiKeys})
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.ReadResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(testCase.publicKey, "")))}

			serviceClientResource.Read(context.Background(), resource.ReadRequest{
				State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(testCase.publicKey, ""))),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			read := stateValueOf(t, response.State)
			require.Len(t, read.AccessKeys, 1)
			assert.Equal(t, "key-recovered", read.AccessKeys[0].KeyId.ValueString())
		})
	}
}

func TestReadServiceClientAccessKey_DoesNotRecoverKeyIdWhenApiKeyDiffersByTrailingPadding(t *testing.T) {
	apiKeys := `[{"keyId": "key-recovered", "publicKey": "` + strings.TrimSuffix(ed25519SpkiBase64, "=") + `"}]`
	server, _ := newRecordingServiceClientServer(serviceClientServerOptions{verificationKeysJSON: apiKeys})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.ReadResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, "")))}

	serviceClientResource.Read(context.Background(), resource.ReadRequest{
		State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, ""))),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	read := stateValueOf(t, response.State)
	require.Len(t, read.AccessKeys, 1)
	assert.Equal(t, "", read.AccessKeys[0].KeyId.ValueString())
}

func TestUpdateServiceClientAccessKey_ReplacingEd25519WithRsa4096CreatesNewKeyThenDeletesOldKeyId(t *testing.T) {
	server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, "key-ed25519")))}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, plannedClientWithKeys(rsa4096SpkiBase64)),
		State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, "key-ed25519"))),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	created := callsMatching(*calls, "POST", "/access-keys")
	require.Len(t, created, 1)
	assert.JSONEq(t, `{"publicKey":"`+rsa4096SpkiBase64+`","algorithm":"ML-DSA-44"}`, created[0].Body)
	deleted := callsMatching(*calls, "DELETE", "/access-keys/")
	require.Len(t, deleted, 1)
	assert.Equal(t, "/v1/clients/sc_test_client/access-keys/key-ed25519", deleted[0].Path)

	updated := stateValueOf(t, response.State)
	require.Len(t, updated.AccessKeys, 1)
	assert.Equal(t, rsa4096SpkiBase64, updated.AccessKeys[0].PublicKey.ValueString())
	assert.Equal(t, "key-created", updated.AccessKeys[0].KeyId.ValueString())
}

func TestUpdateServiceClientAccessKey_UnchangedPublicKeyOfEveryTypeCausesNoKeyRequestsAndKeepsKeyId(t *testing.T) {
	for _, testCase := range publicKeysOfDifferentTypesAndSizes {
		t.Run(testCase.name, func(t *testing.T) {
			server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
			defer server.Close()
			serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
			response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(testCase.publicKey, "key-existing")))}

			serviceClientResource.Update(context.Background(), resource.UpdateRequest{
				Plan:  planOf(t, schemaResponse, plannedClientWithKeys(testCase.publicKey)),
				State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(testCase.publicKey, "key-existing"))),
			}, &response)

			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			assert.Empty(t, callsMatching(*calls, "POST", "/access-keys"))
			assert.Empty(t, callsMatching(*calls, "DELETE", "/access-keys/"))
			updated := stateValueOf(t, response.State)
			require.Len(t, updated.AccessKeys, 1)
			assert.Equal(t, "key-existing", updated.AccessKeys[0].KeyId.ValueString())
		})
	}
}

func TestUpdateServiceClientAccessKey_PublicKeyDifferingOnlyByTrailingNewlineIsAReplacedKey(t *testing.T) {
	server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	withTrailingNewline := ed25519SpkiBase64 + "\n"
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, "key-existing")))}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, plannedClientWithKeys(withTrailingNewline)),
		State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(ed25519SpkiBase64, "key-existing"))),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	require.Len(t, callsMatching(*calls, "POST", "/access-keys"), 1)
	deleted := callsMatching(*calls, "DELETE", "/access-keys/")
	require.Len(t, deleted, 1)
	assert.Equal(t, "/v1/clients/sc_test_client/access-keys/key-existing", deleted[0].Path)
}

func TestUpdateServiceClientAccessKey_KeyWithEmptyKeyIdInStateIsNotDeletedWhenRemoved(t *testing.T) {
	server, calls := newRecordingServiceClientServer(serviceClientServerOptions{})
	defer server.Close()
	serviceClientResource, schemaResponse := newServiceClientResourceUnderTest(t, server)
	response := resource.UpdateResponse{State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(rsa2048SpkiBase64, "")))}

	serviceClientResource.Update(context.Background(), resource.UpdateRequest{
		Plan:  planOf(t, schemaResponse, plannedClientWithKeys()),
		State: stateOf(t, schemaResponse, storedClientWithKeys(storedKey(rsa2048SpkiBase64, ""))),
	}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	assert.Empty(t, callsMatching(*calls, "DELETE", "/access-keys/"))
}

func TestAccessKeyBlockHasOnlyPublicKeyAndKeyIdAttributes(t *testing.T) {
	_, schemaResponse := newServiceClientResourceUnderTest(t, httptest.NewServer(http.NotFoundHandler()))

	accessKeyAttributes := schemaResponse.Schema.GetBlocks()["access_key"].GetNestedObject().GetAttributes()

	attributeNames := []string{}
	for name := range accessKeyAttributes {
		attributeNames = append(attributeNames, name)
	}
	assert.ElementsMatch(t, []string{"public_key", "key_id"}, attributeNames)
	assert.True(t, accessKeyAttributes["public_key"].IsRequired())
	assert.True(t, accessKeyAttributes["key_id"].IsComputed())
}

func TestPublicKeyDescriptionNamesMlDsa44AndTheKmsPublicKey(t *testing.T) {
	_, schemaResponse := newServiceClientResourceUnderTest(t, httptest.NewServer(http.NotFoundHandler()))

	publicKeyAttribute := schemaResponse.Schema.GetBlocks()["access_key"].GetNestedObject().GetAttributes()["public_key"]

	assert.Equal(t, "The ML-DSA-44 public key, base64 encoded DER SubjectPublicKeyInfo, for example the `public_key` of an `aws_kms_public_key` of an `ML_DSA_44` AWS KMS key. Authress registers every access key as ML-DSA-44. Used as the immutable identity for diff matching.", publicKeyAttribute.GetDescription())
}
