package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/vmvarela/terraform-provider-github-enterprise/internal/client"
)

func testProviderSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp provider.SchemaResponse
	New("test")().Schema(context.Background(), provider.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Schema
}

// rawProviderConfig builds a typed tfsdk.Config; every attribute not present
// in set is null, as an omitted configuration block would be.
func rawProviderConfig(t *testing.T, s schema.Schema, set map[string]tftypes.Value) tfsdk.Config {
	t.Helper()
	ctx := context.Background()
	object, ok := s.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatalf("provider schema type is %T, want an object", s.Type().TerraformType(ctx))
	}
	attrs := make(map[string]tftypes.Value, len(object.AttributeTypes))
	for name, typ := range object.AttributeTypes {
		if v, present := set[name]; present {
			attrs[name] = v
		} else {
			attrs[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tfsdk.Config{Schema: s, Raw: tftypes.NewValue(object, attrs)}
}

func configureProvider(t *testing.T, cfg tfsdk.Config) *provider.ConfigureResponse {
	t.Helper()
	var resp provider.ConfigureResponse
	New("test")().Configure(context.Background(), provider.ConfigureRequest{Config: cfg}, &resp)
	return &resp
}

func diagnosticsText(diags diag.Diagnostics) string {
	var b strings.Builder
	for _, d := range diags.Errors() {
		b.WriteString(d.Summary())
		b.WriteString("\n")
		b.WriteString(d.Detail())
		b.WriteString("\n")
	}
	return b.String()
}

// TestProviderConfigure pins configuration precedence and the diagnostics of
// invalid configuration. It must not run in parallel: t.Setenv owns the
// environment, so every variable the provider reads is set explicitly and no
// real environment value is ever read or logged.
func TestProviderConfigure(t *testing.T) {
	ctx := context.Background()
	var gotAuth, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		fmt.Fprint(w, `[]`)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_ENTERPRISE_TOKEN", "")
	t.Setenv("GITHUB_ENTERPRISE_BASE_URL", "")
	t.Setenv("GITHUB_ENTERPRISE_SLUG", "")

	s := testProviderSchema(t)
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }

	// readOnce performs the single observable request against the test server,
	// which is how the test inspects token and version headers.
	readOnce := func(t *testing.T, resp *provider.ConfigureResponse) *providerData {
		t.Helper()
		if resp.Diagnostics.HasError() {
			t.Fatalf("configure failed: %s", diagnosticsText(resp.Diagnostics))
		}
		if resp.ResourceData == nil || resp.DataSourceData == nil {
			t.Fatal("successful configuration produced no client")
		}
		if resp.ResourceData != resp.DataSourceData {
			t.Fatal("resources and data sources did not share one configured client")
		}
		data, ok := resp.ResourceData.(*providerData)
		if !ok {
			t.Fatalf("provider data is %T, want *providerData", resp.ResourceData)
		}
		gotAuth, gotVersion = "", ""
		if _, err := data.client.Teams(ctx, "acme"); err != nil {
			t.Fatalf("single read against the test server: %v", err)
		}
		return data
	}

	t.Run("explicit token beats both environment tokens", func(t *testing.T) {
		t.Setenv("GITHUB_ENTERPRISE_TOKEN", "environment-enterprise-token")
		t.Setenv("GITHUB_TOKEN", "environment-fallback-token")
		cfg := rawProviderConfig(t, s, map[string]tftypes.Value{
			"token":    str("explicit-token"),
			"base_url": str(srv.URL),
		})
		readOnce(t, configureProvider(t, cfg))
		if gotAuth != "Bearer explicit-token" {
			t.Errorf("authorization = %q, want the explicit token", gotAuth)
		}
		if gotVersion != client.DefaultAPIVersion {
			t.Errorf("api version = %q, want %q", gotVersion, client.DefaultAPIVersion)
		}
	})

	t.Run("enterprise environment token beats the fallback", func(t *testing.T) {
		t.Setenv("GITHUB_ENTERPRISE_TOKEN", "environment-enterprise-token")
		t.Setenv("GITHUB_TOKEN", "environment-fallback-token")
		cfg := rawProviderConfig(t, s, map[string]tftypes.Value{"base_url": str(srv.URL)})
		readOnce(t, configureProvider(t, cfg))
		if gotAuth != "Bearer environment-enterprise-token" {
			t.Errorf("authorization = %q, want GITHUB_ENTERPRISE_TOKEN", gotAuth)
		}
	})

	t.Run("github token is the last fallback", func(t *testing.T) {
		t.Setenv("GITHUB_TOKEN", "environment-fallback-token")
		cfg := rawProviderConfig(t, s, map[string]tftypes.Value{"base_url": str(srv.URL)})
		readOnce(t, configureProvider(t, cfg))
		if gotAuth != "Bearer environment-fallback-token" {
			t.Errorf("authorization = %q, want GITHUB_TOKEN", gotAuth)
		}
	})

	t.Run("base url comes from the environment", func(t *testing.T) {
		t.Setenv("GITHUB_ENTERPRISE_BASE_URL", srv.URL)
		t.Setenv("GITHUB_ENTERPRISE_TOKEN", "environment-enterprise-token")
		// Null base_url: only an environment URL can reach the test server.
		readOnce(t, configureProvider(t, rawProviderConfig(t, s, nil)))
		if gotAuth != "Bearer environment-enterprise-token" {
			t.Errorf("authorization = %q", gotAuth)
		}
	})

	t.Run("enterprise slug is inherited from the environment", func(t *testing.T) {
		t.Setenv("GITHUB_ENTERPRISE_SLUG", "acme")
		t.Setenv("GITHUB_ENTERPRISE_TOKEN", "environment-enterprise-token")
		cfg := rawProviderConfig(t, s, map[string]tftypes.Value{"base_url": str(srv.URL)})
		data := readOnce(t, configureProvider(t, cfg))
		if data.enterpriseSlug != "acme" {
			t.Errorf("enterprise slug = %q, want the environment value", data.enterpriseSlug)
		}
	})

	// Rejected configurations never build a client, and their diagnostics
	// explain the problem without echoing tokens or credentials.
	expectRejection := func(t *testing.T, set map[string]tftypes.Value, wantDetail string, secrets ...string) {
		t.Helper()
		resp := configureProvider(t, rawProviderConfig(t, s, set))
		if !resp.Diagnostics.HasError() {
			t.Fatal("invalid configuration was accepted")
		}
		if resp.ResourceData != nil || resp.DataSourceData != nil {
			t.Fatal("invalid configuration still produced a client")
		}
		text := diagnosticsText(resp.Diagnostics)
		if !strings.Contains(text, wantDetail) {
			t.Errorf("diagnostics %q do not explain the rejection", text)
		}
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("diagnostics leak %q", secret)
			}
		}
	}

	t.Run("unknown values are rejected", func(t *testing.T) {
		expectRejection(t, map[string]tftypes.Value{
			"token": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		}, "Unknown provider configuration")
	})

	t.Run("invalid api version is rejected", func(t *testing.T) {
		expectRejection(t, map[string]tftypes.Value{
			"token":       str("explicit-token"),
			"base_url":    str(srv.URL),
			"api_version": str("not-a-date"),
		}, "api_version must be a date in YYYY-MM-DD format")
	})

	t.Run("base url with credentials is rejected", func(t *testing.T) {
		expectRejection(t, map[string]tftypes.Value{
			"token":    str("explicit-token"),
			"base_url": str("https://user:pass@example.invalid/"),
		}, "without credentials", "pass")
	})

	t.Run("invalid enterprise slug is rejected", func(t *testing.T) {
		expectRejection(t, map[string]tftypes.Value{
			"token":           str("super-secret-token"),
			"enterprise_slug": str("Invalid_Slug"),
		}, "enterprise_slug must be a lowercase", "super-secret-token")
	})
}
