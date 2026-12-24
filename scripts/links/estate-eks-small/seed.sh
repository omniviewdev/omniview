#!/usr/bin/env bash
# Seed a local floci with the AWS side of the `estate-eks-small` fixture, and write the scrub table that turns what floci made up into the
# values of the fixture. It needs docker only for floci itself, and `aws` (CLI v2) and `openssl` to fill it.
#
#   docker run -d --name estate-floci --cpus 2 -p 127.0.0.1:4577:4566 \
#     -e FLOCI_STORAGE_MODE=memory -e FLOCI_SERVICES_EC2_MOCK=true -e FLOCI_SERVICES_ELBV2_MOCK=true \
#     -e FLOCI_SERVICES_ECS_MOCK=true -e FLOCI_SERVICES_EKS_MOCK=true floci/floci:latest      # as hack/floci/up.sh runs it, on a port and a name of its own
#   scripts/links/estate-eks-small/seed.sh http://127.0.0.1:4577 /tmp/estate-scrub.txt
#   go run ./scripts/links/estate-eks-small -aws-plugin <checkout> -record http://127.0.0.1:4577 -scrub /tmp/estate-scrub.txt
#
# The AWS repo's hack/floci runs floci for its own estate and keeps its state in a volume, so this seeds a container of its own that holds
# nothing else. Every call goes to the endpoint named in the first argument, which must be on this machine, with static keys that mean
# nothing: no AWS credential or profile of this machine is read.
set -euo pipefail

endpoint=${1:?usage: seed.sh <floci url on this machine> <scrub file to write>}
scrub_file=${2:?usage: seed.sh <floci url on this machine> <scrub file to write>}
case $endpoint in
  http://127.0.0.1:* | http://localhost:* | http://\[::1\]:*) ;;
  *) echo "seed.sh: the endpoint must be on this machine: $endpoint" >&2; exit 2 ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat >"$work/config" <<EOF
[profile estate]
region = eu-west-1
output = json
endpoint_url = $endpoint
EOF
cat >"$work/credentials" <<EOF
[estate]
aws_access_key_id = test
aws_secret_access_key = test
EOF
for variable in $(env | sed -n 's/^\(AWS_[A-Z_]*\)=.*/\1/p'); do unset "$variable"; done
export AWS_CONFIG_FILE=$work/config AWS_SHARED_CREDENTIALS_FILE=$work/credentials AWS_PROFILE=estate AWS_PAGER=""
aws() { command aws "$@"; }

: >"$scrub_file"
# replace FROM TO: the value floci made up, and the value the fixture has in its place.
replace() { printf 'replace\t%s\t%s\n' "$1" "$2" >>"$scrub_file"; }
# id PREFIX N: the N-th identifier of the fixture of that kind, in the form of a real one (a prefix and 17 hex digits).
id() { printf '%s-0a1b2c3d4e5f6%04d' "$1" "$2"; }

account=111122223333
replace 000000000000 $account

# The network. floci makes a default VPC of its own: the estate has none, as an account that deleted it has none.
default_vpc=$(aws ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)
if [[ $default_vpc != None ]]; then
  for subnet in $(aws ec2 describe-subnets --filters Name=vpc-id,Values="$default_vpc" --query 'Subnets[].SubnetId' --output text); do
    aws ec2 delete-subnet --subnet-id "$subnet"
  done
  for gateway in $(aws ec2 describe-internet-gateways --filters Name=attachment.vpc-id,Values="$default_vpc" --query 'InternetGateways[].InternetGatewayId' --output text); do
    aws ec2 detach-internet-gateway --internet-gateway-id "$gateway" --vpc-id "$default_vpc"
    aws ec2 delete-internet-gateway --internet-gateway-id "$gateway"
  done
  aws ec2 delete-vpc --vpc-id "$default_vpc"
fi

vpc=$(aws ec2 create-vpc --cidr-block 10.0.0.0/16 --tag-specifications 'ResourceType=vpc,Tags=[{Key=Name,Value=estate-eks-small}]' --query Vpc.VpcId --output text)
replace "$vpc" "$(id vpc 1)"
subnet_a=$(aws ec2 create-subnet --vpc-id "$vpc" --cidr-block 10.0.1.0/24 --availability-zone eu-west-1a --tag-specifications 'ResourceType=subnet,Tags=[{Key=Name,Value=estate-eks-small-a}]' --query Subnet.SubnetId --output text)
subnet_b=$(aws ec2 create-subnet --vpc-id "$vpc" --cidr-block 10.0.2.0/24 --availability-zone eu-west-1b --tag-specifications 'ResourceType=subnet,Tags=[{Key=Name,Value=estate-eks-small-b}]' --query Subnet.SubnetId --output text)
replace "$subnet_a" "$(id subnet 1)"
replace "$subnet_b" "$(id subnet 2)"
default_group=$(aws ec2 describe-security-groups --filters Name=vpc-id,Values="$vpc" Name=group-name,Values=default --query 'SecurityGroups[0].GroupId' --output text)
replace "$default_group" "$(id sg 5)"

# The four security groups of the Ingress proof, in the order of the fixture of the graph queries (web, shared, edge, bare).
group() { # NAME DESCRIPTION N
  local made
  made=$(aws ec2 create-security-group --group-name "$1" --description "$2" --vpc-id "$vpc" --query GroupId --output text)
  replace "$made" "$(id sg "$3")"
  printf '%s' "$made"
}
sg_web=$(group web-tier 'web tier' 1)
sg_shared=$(group shared-tier 'shared tier' 2)
sg_edge=$(group edge-tier 'edge tier' 3)
sg_bare=$(group k8s-traffic-estate-eks-small-0a1b2c3d4e 'made by the controller' 4)

# Three nodes of the node group, and the volume of one claim.
ami=ami-12345678
replace "$ami" "$(id ami 1)"
node() { # N SUBNET IP
  local made root interface
  made=$(aws ec2 run-instances --image-id "$ami" --count 1 --instance-type t3.medium --subnet-id "$2" --private-ip-address "$3" \
    --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=estate-eks-small-ng-default},{Key=eks:cluster-name,Value=estate-eks-small},{Key=eks:nodegroup-name,Value=ng-default}]' \
    --query 'Instances[0].InstanceId' --output text)
  replace "$made" "$(id i "$1")"
  # The root volume and the network interface of the node, which floci makes with it: the volume of the claim is the first volume.
  root=$(aws ec2 describe-instances --instance-ids "$made" --query 'Reservations[0].Instances[0].BlockDeviceMappings[0].Ebs.VolumeId' --output text)
  interface=$(aws ec2 describe-instances --instance-ids "$made" --query 'Reservations[0].Instances[0].NetworkInterfaces[0].NetworkInterfaceId' --output text)
  replace "$root" "$(id vol "$(($1 + 1))")"
  replace "$interface" "$(id eni "$1")"
}
node 1 "$subnet_a" 10.0.1.11
node 2 "$subnet_b" 10.0.2.12
node 3 "$subnet_a" 10.0.1.13
volume=$(aws ec2 create-volume --availability-zone eu-west-1a --size 20 --volume-type gp3 \
  --tag-specifications 'ResourceType=volume,Tags=[{Key=Name,Value=pvc-0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9},{Key=ebs.csi.aws.com/cluster,Value=true}]' --query VolumeId --output text)
replace "$volume" "$(id vol 1)"

# The two certificates: one RSA and one ECDSA, each made here with a key that is thrown away with the directory.
openssl req -x509 -newkey rsa:2048 -nodes -keyout "$work/rsa.key" -subj '/CN=shop.example.test' -days 3650 -out "$work/rsa.crt" 2>/dev/null
openssl ecparam -name prime256v1 -genkey -noout -out "$work/ec.key"
openssl req -new -x509 -key "$work/ec.key" -subj '/CN=api.shop.example.test' -days 3650 -out "$work/ec.crt"
cert_rsa=$(aws acm import-certificate --certificate "fileb://$work/rsa.crt" --private-key "fileb://$work/rsa.key" --query CertificateArn --output text)
cert_ec=$(aws acm import-certificate --certificate "fileb://$work/ec.crt" --private-key "fileb://$work/ec.key" --query CertificateArn --output text)
replace "${cert_rsa##*/}" 11111111-2222-3333-4444-555555555555
replace "${cert_ec##*/}" aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee

# The roles: the cluster, the nodes, and the one that a service account of the cluster assumes.
trust='{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"eks.amazonaws.com"},"Action":"sts:AssumeRole"}]}'
irsa='{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Federated":"arn:aws:iam::000000000000:oidc-provider/oidc.eks.eu-west-1.amazonaws.com/id/0A1B2C3D4E5F60718293A4B5C6D7E8F9"},"Action":"sts:AssumeRoleWithWebIdentity"}]}'
role() { # NAME POLICY N
  local made
  made=$(aws iam create-role --role-name "$1" --assume-role-policy-document "$2" --query Role.RoleId --output text)
  replace "$made" "$(printf 'AROA0A1B2C3D4E5F6%04d' "$3")"
}
role estate-eks-small-cluster "$trust" 1
role estate-eks-small-nodes "$trust" 2
role shop-web-irsa "$irsa" 3

# The load balancers, the target group of the binding, and the listeners. A load balancer is made with its name, and floci gives it a hash.
balancer() { # NAME TYPE SG TAGHASH FIXTUREHASH FIXTURE-DNS
  local arn dns
  # shellcheck disable=SC2086 # $3 is a list of groups
  arn=$(aws elbv2 create-load-balancer --name "$1" --type "$2" --subnets "$subnet_a" "$subnet_b" --security-groups $3 \
    --tags Key=elbv2.k8s.aws/cluster,Value=estate-eks-small --query 'LoadBalancers[0].LoadBalancerArn' --output text)
  dns=$(aws elbv2 describe-load-balancers --load-balancer-arns "$arn" --query 'LoadBalancers[0].DNSName' --output text)
  replace "$dns" "$5"
  replace "${arn##*/}" "$4"
  printf '%s' "$arn"
}
alb_shared=$(balancer k8s-shared-0a1b2c3d4e application "$sg_web $sg_shared" 50dc6c495c0c9188 k8s-shared-0a1b2c3d4e-1234567890.eu-west-1.elb.amazonaws.com)
alb_bare=$(balancer k8s-bare-9f8e7d6c5b application "$sg_bare" 6d1e4a2b7c9f3a85 k8s-bare-9f8e7d6c5b-0987654321.eu-west-1.elb.amazonaws.com)
balancer edge-nlb network "$sg_edge" 3b2a1c0d9e8f7a6b edge-nlb-5a4b3c2d1e.elb.eu-west-1.amazonaws.com >/dev/null
target_group=$(aws elbv2 create-target-group --name k8s-shop-web-4f3a2b1c9d --protocol HTTP --port 8080 --vpc-id "$vpc" --target-type ip \
  --tags Key=elbv2.k8s.aws/cluster,Value=estate-eks-small --query 'TargetGroups[0].TargetGroupArn' --output text)
replace "${target_group##*/}" 9e8d7c6b5a4f3e2d
listener() { # LB CERT FIXTUREHASH
  local arn
  arn=$(aws elbv2 create-listener --load-balancer-arn "$1" --protocol HTTPS --port 443 --certificates "CertificateArn=$2" \
    --ssl-policy ELBSecurityPolicy-TLS13-1-2-2021-06 --default-actions "Type=forward,TargetGroupArn=$target_group" --query 'Listeners[0].ListenerArn' --output text)
  replace "${arn##*/}" "$3"
  printf '%s' "$arn"
}
listener_web=$(listener "$alb_shared" "$cert_rsa" f2f7dc8efc522ab2)
listener "$alb_bare" "$cert_ec" 0a9b8c7d6e5f4a3b >/dev/null
aws elbv2 add-listener-certificates --listener-arn "$listener_web" --certificates "CertificateArn=$cert_ec" >/dev/null

# The repository of the image that the Pod runs, the log group of the cluster, and the cluster with its node group.
aws ecr create-repository --repository-name shop/web --tags Key=app,Value=shop >/dev/null
replace "000000000000.dkr.ecr.eu-west-1.localhost:4566" "$account.dkr.ecr.eu-west-1.amazonaws.com"
aws logs create-log-group --log-group-name /aws/eks/estate-eks-small/cluster >/dev/null
role_arn() { aws iam get-role --role-name "$1" --query Role.Arn --output text; }
aws eks create-cluster --name estate-eks-small --role-arn "$(role_arn estate-eks-small-cluster)" --kubernetes-version 1.34 \
  --resources-vpc-config "subnetIds=$subnet_a,$subnet_b" --tags app=shop >/dev/null
endpoint=$(aws eks describe-cluster --name estate-eks-small --query cluster.endpoint --output text)
issuer=$(aws eks describe-cluster --name estate-eks-small --query cluster.identity.oidc.issuer --output text)
replace "$issuer" https://oidc.eks.eu-west-1.amazonaws.com/id/0A1B2C3D4E5F60718293A4B5C6D7E8F9
replace "$endpoint" "@cluster-endpoint@"
cluster_group=$(aws eks describe-cluster --name estate-eks-small --query cluster.resourcesVpcConfig.clusterSecurityGroupId --output text)
replace "$cluster_group" "$(id sg 6)"
nodegroup=$(aws eks create-nodegroup --cluster-name estate-eks-small --nodegroup-name ng-default --node-role "$(role_arn estate-eks-small-nodes)" \
  --subnets "$subnet_a" "$subnet_b" --scaling-config minSize=3,maxSize=3,desiredSize=3 --instance-types t3.medium --tags app=shop \
  --query nodegroup.nodegroupArn --output text)
replace "${nodegroup##*/}" 0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9

echo "seeded $endpoint; scrub table: $scrub_file ($(wc -l <"$scrub_file" | tr -d ' ') values)"
