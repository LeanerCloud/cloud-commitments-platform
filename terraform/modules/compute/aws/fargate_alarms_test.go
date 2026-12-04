package aws_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

func parseHCLBody(t *testing.T, path string) (*hclsyntax.Body, []byte) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	file, diags := hclsyntax.ParseConfig(src, path, hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		t.Fatalf("parse %s: %s", path, diags.Error())
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		t.Fatalf("unexpected HCL body type %T in %s", file.Body, path)
	}
	return body, src
}

func findBlock(body *hclsyntax.Body, blockType string, labels ...string) *hclsyntax.Block {
	for _, b := range body.Blocks {
		if b.Type != blockType || len(b.Labels) != len(labels) {
			continue
		}
		match := true
		for i := range labels {
			if b.Labels[i] != labels[i] {
				match = false
				break
			}
		}
		if match {
			return b
		}
	}
	return nil
}

func exprTraversal(expr hclsyntax.Expression) (string, bool) {
	st, ok := expr.(*hclsyntax.ScopeTraversalExpr)
	if !ok {
		return "", false
	}
	parts := make([]string, 0, len(st.Traversal))
	for _, step := range st.Traversal {
		switch s := step.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, s.Name)
		case hcl.TraverseAttr:
			parts = append(parts, s.Name)
		default:
			return "", false
		}
	}
	return strings.Join(parts, "."), true
}

func attrTraversal(body *hclsyntax.Body, name string) (string, bool) {
	attr, ok := body.Attributes[name]
	if !ok {
		return "", false
	}
	return exprTraversal(attr.Expr)
}

func assertAttrTraversal(t *testing.T, body *hclsyntax.Body, blockDesc, attrName, want string) {
	t.Helper()
	got, ok := attrTraversal(body, attrName)
	if !ok || got != want {
		t.Errorf("%s must set %s = %s (got %q)", blockDesc, attrName, want, got)
	}
}

func templateParts(src []byte, expr hclsyntax.Expression) ([]string, bool) {
	te, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(te.Parts))
	for _, p := range te.Parts {
		switch node := p.(type) {
		case *hclsyntax.LiteralValueExpr:
			r := node.Range()
			out = append(out, "lit:"+string(src[r.Start.Byte:r.End.Byte]))
		case *hclsyntax.ScopeTraversalExpr:
			tr, ok := exprTraversal(node)
			if !ok {
				return nil, false
			}
			out = append(out, "ref:"+tr)
		default:
			return nil, false
		}
	}
	return out, true
}

func assertTemplateParts(t *testing.T, src []byte, expr hclsyntax.Expression, desc string, want []string) {
	t.Helper()
	got, ok := templateParts(src, expr)
	if !ok || len(got) != len(want) {
		t.Errorf("%s template mismatch: got %v, want %v", desc, got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s template part[%d]: got %q, want %q", desc, i, got[i], want[i])
		}
	}
}

func TestFargateCloudWatchAlarmsWireAlarmActions(t *testing.T) {
	varsBody, _ := parseHCLBody(t, filepath.Join("fargate", "variables.tf"))
	v := findBlock(varsBody, "variable", "alarm_actions")
	if v == nil {
		t.Fatal(`fargate/variables.tf must declare variable "alarm_actions"`)
	}
	typeAttr, ok := v.Body.Attributes["type"]
	if !ok {
		t.Error(`variable "alarm_actions" must declare type = list(string)`)
	} else {
		fn, isFn := typeAttr.Expr.(*hclsyntax.FunctionCallExpr)
		var elem string
		if isFn && len(fn.Args) == 1 {
			elem, _ = exprTraversal(fn.Args[0])
		}
		if !isFn || fn.Name != "list" || elem != "string" {
			t.Error(`variable "alarm_actions" must have type = list(string)`)
		}
	}
	defAttr, ok := v.Body.Attributes["default"]
	if !ok {
		t.Error(`variable "alarm_actions" must declare default = []`)
	} else if tup, isTup := defAttr.Expr.(*hclsyntax.TupleConsExpr); !isTup || len(tup.Exprs) != 0 {
		t.Error(`variable "alarm_actions" must default to []`)
	}

	files, err := filepath.Glob(filepath.Join("fargate", "*.tf"))
	if err != nil {
		t.Fatalf("glob fargate/*.tf: %v", err)
	}
	alarms := make(map[string]*hclsyntax.Block)
	for _, f := range files {
		body, _ := parseHCLBody(t, f)
		for _, b := range body.Blocks {
			if b.Type == "resource" && len(b.Labels) == 2 && b.Labels[0] == "aws_cloudwatch_metric_alarm" {
				alarms[b.Labels[1]] = b
			}
		}
	}
	for _, req := range []string{"cpu_high", "memory_high", "task_count_low"} {
		if _, ok := alarms[req]; !ok {
			t.Errorf("fargate module must define aws_cloudwatch_metric_alarm.%s", req)
		}
	}
	for name, b := range alarms {
		desc := "aws_cloudwatch_metric_alarm." + name
		assertAttrTraversal(t, b.Body, desc, "alarm_actions", "var.alarm_actions")
		assertAttrTraversal(t, b.Body, desc, "ok_actions", "var.alarm_actions")
	}
}

func findLocalAttr(body *hclsyntax.Body, name string) (*hclsyntax.Attribute, bool) {
	for _, b := range body.Blocks {
		if b.Type == "locals" {
			if attr, ok := b.Body.Attributes[name]; ok {
				return attr, true
			}
		}
	}
	return nil, false
}

func TestAWSEnvWiresFargateAlarmActionsWhenMonitoringEnabled(t *testing.T) {
	root := repoRoot(t)
	awsDir := filepath.Join(root, "terraform", "environments", "aws")

	computeBody, _ := parseHCLBody(t, filepath.Join(awsDir, "compute.tf"))
	fargateMod := findBlock(computeBody, "module", "compute_fargate")
	if fargateMod == nil {
		t.Fatal(`terraform/environments/aws/compute.tf has no module "compute_fargate"`)
	}
	assertAttrTraversal(t, fargateMod.Body, `module "compute_fargate"`, "alarm_actions", "local.fargate_alarm_actions")

	monBody, monSrc := parseHCLBody(t, filepath.Join(awsDir, "monitoring.tf"))
	monMod := findBlock(monBody, "module", "monitoring")
	if monMod == nil {
		t.Fatal(`terraform/environments/aws/monitoring.tf has no module "monitoring"`)
	}
	assertAttrTraversal(t, monMod.Body, `module "monitoring"`, "stack_name", "local.stack_name")

	actionsAttr, ok := findLocalAttr(monBody, "fargate_alarm_actions")
	if !ok {
		t.Fatal(`monitoring.tf must define local.fargate_alarm_actions`)
	}
	cond, isCond := actionsAttr.Expr.(*hclsyntax.ConditionalExpr)
	if !isCond {
		t.Fatal(`local.fargate_alarm_actions must be a conditional gated on var.enable_monitoring`)
	}
	if got, hasCond := exprTraversal(cond.Condition); !hasCond || got != "var.enable_monitoring" {
		t.Errorf("local.fargate_alarm_actions condition must be var.enable_monitoring (got %q)", got)
	}
	trueTup, isTrueTup := cond.TrueResult.(*hclsyntax.TupleConsExpr)
	if !isTrueTup || len(trueTup.Exprs) != 1 {
		t.Error("local.fargate_alarm_actions true branch must be [local.monitoring_sns_topic_arn]")
	} else if got, hasElem := exprTraversal(trueTup.Exprs[0]); !hasElem || got != "local.monitoring_sns_topic_arn" {
		t.Errorf("local.fargate_alarm_actions true branch element must be local.monitoring_sns_topic_arn (got %q)", got)
	}
	if falseTup, isFalseTup := cond.FalseResult.(*hclsyntax.TupleConsExpr); !isFalseTup || len(falseTup.Exprs) != 0 {
		t.Error("local.fargate_alarm_actions false branch must be []")
	}

	arnAttr, ok := findLocalAttr(monBody, "monitoring_sns_topic_arn")
	if !ok {
		t.Fatal(`monitoring.tf must define local.monitoring_sns_topic_arn`)
	}
	assertTemplateParts(t, monSrc, arnAttr.Expr, "local.monitoring_sns_topic_arn", []string{
		"lit:arn:",
		"ref:data.aws_partition.current.partition",
		"lit::sns:",
		"ref:var.region",
		"lit::",
		"ref:data.aws_caller_identity.current.account_id",
		"lit::",
		"ref:local.stack_name",
		"lit:-alerts",
	})

	mainBody, _ := parseHCLBody(t, filepath.Join(awsDir, "main.tf"))
	if findBlock(mainBody, "data", "aws_partition", "current") == nil {
		t.Error(`terraform/environments/aws/main.tf must declare data "aws_partition" "current"`)
	}

	monModBody, monModSrc := parseHCLBody(t, filepath.Join(root, "terraform", "modules", "monitoring", "aws", "main.tf"))
	topic := findBlock(monModBody, "resource", "aws_sns_topic", "alerts")
	if topic == nil {
		t.Fatal(`monitoring module has no resource "aws_sns_topic" "alerts"`)
	}
	nameAttr, ok := topic.Body.Attributes["name"]
	if !ok {
		t.Fatal(`aws_sns_topic.alerts must set name`)
	}
	assertTemplateParts(t, monModSrc, nameAttr.Expr, "aws_sns_topic.alerts.name", []string{
		"ref:var.stack_name",
		"lit:-alerts",
	})
}
