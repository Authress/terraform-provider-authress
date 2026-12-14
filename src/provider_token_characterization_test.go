package authress

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	authress "github.com/authress/authress-sdk.go"
	"github.com/authress/authress-sdk.go/providers/jwt"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//go:embed testdata/pqc-fixtures.json
var pqcFixturesJSON []byte

type pqcFixtures struct {
	Tokens map[string]struct {
		Token string `json:"token"`
	} `json:"tokens"`
}

const (
	validAccountAud        = `{"aud":"https://acc_fixture.api.authress.io","sub":"user_fixture"}`
	validAccountAudUrl     = "https://acc_fixture.api.authress.io"
	eddsaHeader            = `{"alg":"EdDSA","kid":"ed-1","typ":"at+jwt"}`
	unknownAlgHeader       = `{"alg":"FALCON-512","kid":"x-1","typ":"at+jwt"}`
	smallEdDSASignature    = "1qIMnjGFJk2k_5Jd3JWvf5Yhav9ME7RGL5wsUbHHF2mVlEuCjwGRkChW3aY3gnQsBrvdN63gkwcYBXp6LNfoAw"
	serviceClientAccessKey = "sc_fixture.key_abc123.acc_fixture.MC4CAQAwBQYDK2VwBCIEIGJhc2U2NHBrY3M4ZmFrZXByaXZhdGVrZXlieXRlcw"
)

func loadPqcFixtures(t *testing.T) pqcFixtures {
	t.Helper()
	var fixtures pqcFixtures
	require.NoError(t, json.Unmarshal(pqcFixturesJSON, &fixtures))
	return fixtures
}

func base64UrlJson(rawJson string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(rawJson))
}

func mlDsa44HeaderAndSignature(t *testing.T) (header string, signature string) {
	t.Helper()
	parts := strings.Split(loadPqcFixtures(t).Tokens["validMlDsa44"].Token, ".")
	require.Len(t, parts, 3)
	return parts[0], parts[2]
}

func largeMlDsa44TokenWithProviderAudience(t *testing.T) string {
	t.Helper()
	header, signature := mlDsa44HeaderAndSignature(t)
	return header + "." + base64UrlJson(validAccountAud) + "." + signature
}

func TestExtractApiUrlFromJwt_SmallEdDSATokenReturnsAud(t *testing.T) {
	token := base64UrlJson(eddsaHeader) + "." + base64UrlJson(validAccountAud) + "." + smallEdDSASignature

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
	assert.Less(t, len(token), 400)
}

func TestExtractApiUrlFromJwt_LargeMlDsa44TokenReturnsAud(t *testing.T) {
	token := largeMlDsa44TokenWithProviderAudience(t)

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
	assert.Equal(t, 3387, len(token))
}

func TestExtractApiUrlFromJwt_UnknownHeaderAlgReturnsAud(t *testing.T) {
	token := base64UrlJson(unknownAlgHeader) + "." + base64UrlJson(validAccountAud) + "." + smallEdDSASignature

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
}

func TestExtractApiUrlFromJwt_UndecodableHeaderIsNeverParsed(t *testing.T) {
	token := "!!not-base64-or-json!!." + base64UrlJson(validAccountAud) + ".c2ln"

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
}

func TestExtractApiUrlFromJwt_SignatureIsNeverVerified(t *testing.T) {
	token := base64UrlJson(eddsaHeader) + "." + base64UrlJson(validAccountAud) + ".not-a-real-signature"

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
}

func TestExtractApiUrlFromJwt_TwoPartTokenWithoutSignatureIsAcceptedDespiteErrorMessage(t *testing.T) {
	token := base64UrlJson(eddsaHeader) + "." + base64UrlJson(validAccountAud)

	audUrl, err := extractApiUrlFromJwt(token)

	require.NoError(t, err)
	assert.Equal(t, validAccountAudUrl, audUrl)
}

func TestExtractApiUrlFromJwt_TokenWithoutDotsIsRejected(t *testing.T) {
	_, err := extractApiUrlFromJwt("nodotsatall")

	assert.EqualError(t, err, "token is not a valid JWT (expected 3 dot-separated parts)")
}

func TestExtractApiUrlFromJwt_FixtureMlDsa44TokenIsRejectedForItsAudNotItsAlgorithm(t *testing.T) {
	token := loadPqcFixtures(t).Tokens["validMlDsa44"].Token

	_, err := extractApiUrlFromJwt(token)

	assert.EqualError(t, err, "the 'aud' claim in your token must match 'https://{accountId}.api.authress.io'. "+
		"Got: acc_fixture.accounts.authress.io. Update your GitHub/GitLab OIDC token audience configuration.")
}

func TestExtractApiUrlFromJwt_FixtureEdDSATokenIsRejectedWithTheSameAudError(t *testing.T) {
	token := loadPqcFixtures(t).Tokens["validEdDSA"].Token

	_, err := extractApiUrlFromJwt(token)

	assert.EqualError(t, err, "the 'aud' claim in your token must match 'https://{accountId}.api.authress.io'. "+
		"Got: acc_fixture.accounts.authress.io. Update your GitHub/GitLab OIDC token audience configuration.")
}

// The JSON parser's own message text is not asserted: Go 1.25 quotes the rejected byte as '\u0091' and Go 1.27 (encoding/json rebuilt on json/v2) as '\x91'.
// Both are a *json.SyntaxError, which is what the provider depends on.
func assertJsonPayloadParseError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "failed to parse JWT payload: "), err.Error())
	var syntaxError *json.SyntaxError
	assert.ErrorAs(t, err, &syntaxError)
}

func TestExtractApiUrlFromJwt_ServiceClientAccessKeyIsRejectedAsUnparseablePayload(t *testing.T) {
	_, err := extractApiUrlFromJwt(serviceClientAccessKey)

	assertJsonPayloadParseError(t, err)
}

func TestExtractApiUrlFromJwt_PayloadThatIsNotJsonIsRejectedAsUnparseablePayload(t *testing.T) {
	_, err := extractApiUrlFromJwt(base64UrlJson(eddsaHeader) + "." + base64UrlJson("not json") + "." + smallEdDSASignature)

	assertJsonPayloadParseError(t, err)
}

func TestExtractApiUrlFromJwt_PayloadWithoutAudIsRejected(t *testing.T) {
	_, err := extractApiUrlFromJwt(base64UrlJson(eddsaHeader) + "." + base64UrlJson(`{"sub":"user_fixture"}`) + "." + smallEdDSASignature)

	assert.EqualError(t, err, "JWT missing 'aud' claim")
}

func TestExtractApiUrlFromJwt_PayloadWhoseAudIsNotAStringIsRejectedAsMissingAud(t *testing.T) {
	_, err := extractApiUrlFromJwt(base64UrlJson(eddsaHeader) + "." + base64UrlJson(`{"aud":["https://acc_fixture.api.authress.io"]}`) + "." + smallEdDSASignature)

	assert.EqualError(t, err, "JWT missing 'aud' claim")
}

func TestExtractApiUrlFromJwt_ServiceClientAccessKeyWhoseKeyIdLengthIsNotBase64ValidIsRejectedAsUndecodablePayload(t *testing.T) {
	_, err := extractApiUrlFromJwt("sc_fixture.key_abc12.acc_fixture.MC4CAQAwBQYDK2VwBCIEIGJhc2U2NHBrY3M4ZmFrZXByaXZhdGVrZXlieXRlcw")

	require.Error(t, err)
	assert.EqualError(t, err, "failed to decode JWT payload: illegal base64 data at input byte 8")
}

func providerConfigureRequest(t *testing.T, accessKey *string) provider.ConfigureRequest {
	t.Helper()
	ctx := context.Background()
	schemaResponse := &provider.SchemaResponse{}
	(&authressProvider{}).Schema(ctx, provider.SchemaRequest{}, schemaResponse)

	var accessKeyValue tftypes.Value
	if accessKey == nil {
		accessKeyValue = tftypes.NewValue(tftypes.String, nil)
	} else {
		accessKeyValue = tftypes.NewValue(tftypes.String, *accessKey)
	}
	objectType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"access_key": tftypes.String}}
	return provider.ConfigureRequest{Config: tfsdk.Config{
		Schema: schemaResponse.Schema,
		Raw:    tftypes.NewValue(objectType, map[string]tftypes.Value{"access_key": accessKeyValue}),
	}}
}

func TestProviderConfigure_ServiceClientAccessKeyInProviderBlockIsRejectedAsInvalidToken(t *testing.T) {
	t.Setenv("AUTHRESS_KEY", "")
	accessKey := serviceClientAccessKey
	response := &provider.ConfigureResponse{}

	(&authressProvider{}).Configure(context.Background(), providerConfigureRequest(t, &accessKey), response)

	require.True(t, response.Diagnostics.HasError())
	require.Len(t, response.Diagnostics.Errors(), 1)
	assert.Equal(t, "Invalid Authress Token", response.Diagnostics.Errors()[0].Summary())
	assert.True(t, strings.HasPrefix(response.Diagnostics.Errors()[0].Detail(), "failed to parse JWT payload: "), response.Diagnostics.Errors()[0].Detail())
	assert.Nil(t, response.ResourceData)
}

func TestProviderConfigure_ServiceClientAccessKeyInEnvironmentIsRejectedAsInvalidToken(t *testing.T) {
	t.Setenv("AUTHRESS_KEY", serviceClientAccessKey)
	response := &provider.ConfigureResponse{}

	(&authressProvider{}).Configure(context.Background(), providerConfigureRequest(t, nil), response)

	require.True(t, response.Diagnostics.HasError())
	require.Len(t, response.Diagnostics.Errors(), 1)
	assert.Equal(t, "Invalid Authress Token", response.Diagnostics.Errors()[0].Summary())
	assert.True(t, strings.HasPrefix(response.Diagnostics.Errors()[0].Detail(), "failed to parse JWT payload: "), response.Diagnostics.Errors()[0].Detail())
}

func TestProviderConfigure_ProviderBlockAccessKeyTakesPrecedenceOverEnvironment(t *testing.T) {
	t.Setenv("AUTHRESS_KEY", largeMlDsa44TokenWithProviderAudience(t))
	accessKey := serviceClientAccessKey
	response := &provider.ConfigureResponse{}

	(&authressProvider{}).Configure(context.Background(), providerConfigureRequest(t, &accessKey), response)

	require.True(t, response.Diagnostics.HasError())
	assert.Equal(t, "Invalid Authress Token", response.Diagnostics.Errors()[0].Summary())
}

func TestResolveCustomDomain_SendsTheFullLargeTokenUnchangedAsBearer(t *testing.T) {
	token := largeMlDsa44TokenWithProviderAudience(t)
	var capturedAuthorization string
	var capturedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuthorization = r.Header.Get("Authorization")
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"webHostFqdn":"auth.example.com"}`))
	}))
	defer server.Close()

	customDomain, err := resolveCustomDomain(server.URL, "acc_fixture", token)

	require.NoError(t, err)
	assert.Equal(t, "https://auth.example.com", customDomain)
	assert.Equal(t, "/v1/accounts/acc_fixture", capturedPath)
	assert.Equal(t, "Bearer "+token, capturedAuthorization)
}

func TestResolveCustomDomain_WithoutCustomDomainFallsBackToAudUrl(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer server.Close()

	customDomain, err := resolveCustomDomain(server.URL, "acc_fixture", "any.token.value")

	require.NoError(t, err)
	assert.Equal(t, server.URL, customDomain)
}

func TestSdkClientBuiltByProvider_SendsTheLargeTokenUnchangedAsBearer(t *testing.T) {
	token := largeMlDsa44TokenWithProviderAudience(t)
	var capturedAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuthorization = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(testServiceClientJSON))
	}))
	defer server.Close()
	serverUrl, err := url.Parse(server.URL)
	require.NoError(t, err)
	client := authress.NewAuthressClient(authress.AuthressSettings{AuthressApiUrl: serverUrl}, jwt.NewTokenProvider(token))

	_, _, err = client.ServiceClients.GetClient(context.Background(), "sc_test_client")

	require.NoError(t, err)
	assert.Equal(t, "Bearer "+token, capturedAuthorization)
}

func TestSdkClientBuiltByProvider_SendsAServiceClientAccessKeyUnchangedAsBearer(t *testing.T) {
	var capturedAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuthorization = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(testServiceClientJSON))
	}))
	defer server.Close()
	serverUrl, err := url.Parse(server.URL)
	require.NoError(t, err)
	client := authress.NewAuthressClient(authress.AuthressSettings{AuthressApiUrl: serverUrl}, jwt.NewTokenProvider(serviceClientAccessKey))

	_, _, err = client.ServiceClients.GetClient(context.Background(), "sc_test_client")

	require.NoError(t, err)
	assert.Equal(t, "Bearer "+serviceClientAccessKey, capturedAuthorization)
}
