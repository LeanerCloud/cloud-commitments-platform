#!/usr/bin/env bash
# aws-iam-parity-marketplace-cases.sh
#
# EC2 Reserved Instance Marketplace parity test cases sourced by
# scripts/test-aws-iam-parity.sh (uses its new_fixture, run_case, and REPO_ROOT).

# Case 29: a federation template missing an EC2 RI Marketplace action fails.
FIX29=$(new_fixture drift-marketplace-single)
grep -v 'ec2:CreateReservedInstancesListing' \
  "$REPO_ROOT/iac/federation/aws-target/terraform/main.tf" \
  > "$FIX29/iac/federation/aws-target/terraform/main.tf"
run_case "federation drift (target TF missing ec2:CreateReservedInstancesListing) exits 1" 1 --root "$FIX29"

# Case 30: all federation flavors omitting the RI Marketplace actions stays in
# federation parity, so the required customer-account check must catch it.
FIX30=$(new_fixture drift-marketplace-all-federation)
for f in iac/federation/aws-cross-account/cloudformation/template.yaml iac/federation/aws-cross-account/terraform/main.tf \
  iac/federation/aws-target/cloudformation/template.yaml iac/federation/aws-target/terraform/main.tf \
  internal/iacfiles/templates/aws-cross-account-cli.sh.tmpl internal/iacfiles/templates/aws-wif-cli.sh.tmpl \
  cloudformation/stacks/CUDly-CrossAccount/template.yaml; do
  sed -e 's/ec2:CreateReservedInstancesListing//g' \
      -e 's/ec2:DescribeReservedInstancesListings//g' \
      -e 's/ec2:CancelReservedInstancesListing//g' \
      "$REPO_ROOT/$f" > "$FIX30/$f"
done
run_case "RI Marketplace actions missing from all federation flavors (parity holds) exits 1" 1 --root "$FIX30"

# Case 31: legacy CUDly-CrossAccount stack missing CancelReservedInstancesListing.
FIX31=$(new_fixture drift-marketplace-cross-account-stack)
grep -v 'ec2:CancelReservedInstancesListing$' \
  "$REPO_ROOT/cloudformation/stacks/CUDly-CrossAccount/template.yaml" \
  > "$FIX31/cloudformation/stacks/CUDly-CrossAccount/template.yaml"
run_case "CrossAccount stack missing ec2:CancelReservedInstancesListing exits 1" 1 --root "$FIX31"
