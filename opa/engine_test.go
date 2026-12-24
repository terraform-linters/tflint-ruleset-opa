package opa

import (
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/hashicorp/hcl/v2"
	"github.com/open-policy-agent/opa/v1/loader"
	"github.com/open-policy-agent/opa/v1/version"
	"github.com/terraform-linters/tflint-ruleset-opa/opa/funcs"
	"github.com/terraform-linters/tflint-ruleset-opa/opa/tester"
)

func TestRunQuery(t *testing.T) {
	tests := []struct {
		name     string
		policies map[string]string
		config   map[string]string
		want     []*funcs.Issue
		err      string
	}{
		{
			name: "simple policy",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	issue := tflint.issue("example issue", terraform.module_range())
}`,
			},
			want: []*funcs.Issue{{Message: "example issue", Range: hcl.Range{Filename: "main.tf", Start: hcl.InitialPos, End: hcl.InitialPos}}},
		},
		{
			name: "store data",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	issue := tflint.issue(sprintf("data.foo is %s", [data.foo]), terraform.module_range())
}`,
				"data.yaml": `foo: bar`,
			},
			want: []*funcs.Issue{{Message: "data.foo is bar", Range: hcl.Range{Filename: "main.tf", Start: hcl.InitialPos, End: hcl.InitialPos}}},
		},
		{
			name: "terraform functions",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	resources := terraform.resources("aws_instance", {"instance_type": "string"}, {})
	instance_type := resources[_].config.instance_type

	instance_type.value != "t2.micro"

	issue := tflint.issue("t2.micro is only allowed", instance_type.range)
}`,
			},
			config: map[string]string{
				"main.tf": `
resource "aws_instance" "main" {
	instance_type = "t1.micro"
}`,
			},
			want: []*funcs.Issue{{Message: "t2.micro is only allowed", Range: hcl.Range{Filename: "main.tf", Start: hcl.Pos{Line: 3}, End: hcl.Pos{Line: 3}}}},
		},
		{
			name: "check block name",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	check := terraform.checks({}, {})[_]
	check.name == "health_check"

	issue := tflint.issue("health_check is not allowed", check.decl_range)
}`,
			},
			config: map[string]string{
				"main.tf": `
check "health_check" {
}`,
			},
			want: []*funcs.Issue{{Message: "health_check is not allowed", Range: hcl.Range{Filename: "main.tf", Start: hcl.Pos{Line: 2}, End: hcl.Pos{Line: 2}}}},
		},
		{
			name: "runtime",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	issue := tflint.issue(sprintf("OPA version: %s", [opa.runtime().version]), terraform.module_range())
}`,
			},
			want: []*funcs.Issue{{Message: fmt.Sprintf("OPA version: %s", version.Version), Range: hcl.Range{Filename: "main.tf", Start: hcl.InitialPos, End: hcl.InitialPos}}},
		},
		{
			name: "strict mode",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	unused := "foo"
	issue := tflint.issue("example issue", terraform.module_range())
}`,
			},
			err: "bundle activation failed: 1 error occurred: main.rego:7: rego_compile_error: assigned var unused unused",
		},
		{
			name: "builtin errors",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	resources := terraform.resources("*", {}, {"unknown": "option"})
	resource := resources[_]
	issue := tflint.issue("example issue", resource.decl_range)
}`,
			},
			err: "main.rego:7: eval_builtin_error: terraform.resources: unknown option: unknown",
		},
		{
			name: "invalid issue",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test if {
	"foo" == "foo"
}`,
			},
			err: "issue is not set, got bool",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fs := fstest.MapFS{}
			for path, content := range test.policies {
				fs[path] = &fstest.MapFile{Data: []byte(content)}
			}

			ret, err := loader.NewFileLoader().WithFS(fs).Filtered([]string{"."}, nil)
			if err != nil {
				t.Fatal(err)
			}

			store, err := ret.Store()
			if err != nil {
				t.Fatal(err)
			}

			engine, err := NewEngine(store, ret.ParsedModules())
			if err != nil {
				t.Fatal(err)
			}

			runner, diags := tester.NewRunner(test.config)
			if diags.HasErrors() {
				t.Fatal(diags)
			}

			got, err := engine.RunQuery(&Rule{regoName: "deny_test"}, runner)
			if err != nil {
				if err.Error() != test.err {
					t.Fatalf(`expect "%s", but got "%s"`, test.err, err.Error())
				}
				return
			}
			if err == nil && test.err != "" {
				t.Fatal("should return an error, but it does not")
			}

			opt := cmpopts.IgnoreFields(hcl.Pos{}, "Column", "Byte")
			if diff := cmp.Diff(test.want, got, opt); diff != "" {
				t.Error(diff)
			}
		})
	}
}

func TestRunTest(t *testing.T) {
	tests := []struct {
		name     string
		policies map[string]string
		want     []*funcs.Issue
		err      string
	}{
		{
			name: "simple policy",
			policies: map[string]string{
				"main_test.rego": `
package tflint

import rego.v1

test_deny if {
	"foo" == "bar"
}`,
			},
			want: []*funcs.Issue{{Message: "test failed"}},
		},
		{
			name: "store data",
			policies: map[string]string{
				"main_test.rego": `
package tflint

import rego.v1

test_deny if {
	"foo" == data.foo
}`,
				"data.yaml": `foo: bar`,
			},
			want: []*funcs.Issue{{Message: "test failed"}},
		},
		{
			name: "terraform functions",
			policies: map[string]string{
				"main.rego": `
package tflint

import rego.v1

deny_test contains issue if {
	resources := terraform.resources("aws_instance", {"instance_type": "string"}, {})
	instance_type := resources[_].config.instance_type

	instance_type.value != "t2.micro"

	issue := tflint.issue("t2.micro is only allowed", instance_type.range)
}`,
				"main_test.rego": `
package tflint

import rego.v1

mock_resources(type, schema, options) := terraform.mock_resources(type, schema, options, {"main.tf": ` + "`" + `
resource "aws_instance" "main" {
	instance_type = "t1.micro"
}` + "`" + `})

test_deny if {
	count(deny_test) == 0 with terraform.resources as mock_resources
}
				`,
			},
			want: []*funcs.Issue{{Message: "test failed"}},
		},
		{
			name: "runtime",
			policies: map[string]string{
				"main_test.rego": `
package tflint

import rego.v1

test_deny if {
	"foo" == opa.runtime().version
}`,
			},
			want: []*funcs.Issue{{Message: "test failed"}},
		},
		{
			name: "other tests containing the same name",
			policies: map[string]string{
				"main_test.rego": `
package tflint

import rego.v1

test_deny if {
	"foo" == "foo"
}

test_deny_suffixed if {
	"foo" == "bar"
}`,
			},
			want: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fs := fstest.MapFS{}
			for path, content := range test.policies {
				fs[path] = &fstest.MapFile{Data: []byte(content)}
			}

			ret, err := loader.NewFileLoader().WithFS(fs).Filtered([]string{"."}, nil)
			if err != nil {
				t.Fatal(err)
			}

			store, err := ret.Store()
			if err != nil {
				t.Fatal(err)
			}

			engine, err := NewEngine(store, ret.ParsedModules())
			if err != nil {
				t.Fatal(err)
			}

			runner, diags := tester.NewRunner(map[string]string{})
			if diags.HasErrors() {
				t.Fatal(diags)
			}

			got, err := engine.RunTest(&TestRule{regoName: "test_deny"}, runner)
			if err != nil {
				if err.Error() != test.err {
					t.Fatalf(`expect "%s", but got "%s"`, test.err, err.Error())
				}
				return
			}
			if err == nil && test.err != "" {
				t.Fatal("should return an error, but it does not")
			}

			opt := cmpopts.IgnoreFields(hcl.Pos{}, "Column", "Byte")
			if diff := cmp.Diff(test.want, got, opt); diff != "" {
				t.Error(diff)
			}
		})
	}
}
