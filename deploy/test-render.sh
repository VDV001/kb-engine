#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
chart=deploy/helm/kbengine
work=$(mktemp -d)
trap 'rm -r "$work"' EXIT

helm lint "$chart"
helm template kbengine "$chart" > "$work/helm.yaml"
helm template kbengine "$chart" --set auth.mode=public \
  --set serviceMonitor.enabled=true > "$work/helm-public.yaml"
helm template kbengine "$chart" --set serviceMonitor.enabled=true \
  --set auth.existingSecret=custom-auth --set catalog.source=s3 \
  --set catalog.s3.region=eu-central-1 > "$work/helm-s3.yaml"
kubectl kustomize deploy/k8s/base > "$work/base.yaml"
for overlay in ci ci-demo ci-negative; do
  kubectl kustomize "deploy/k8s/overlays/$overlay" > "$work/$overlay.yaml"
done

if helm template kbengine "$chart" --set auth.mode=typo > "$work/error" 2>&1; then
  echo "Helm accepted an unknown auth mode" >&2
  exit 1
fi
grep -F 'auth.mode must be bearer or public' "$work/error"

if helm template kbengine "$chart" --set auth.existingSecret= > "$work/error" 2>&1; then
  echo "Helm accepted an empty Secret name in bearer mode" >&2
  exit 1
fi
grep -F 'auth.existingSecret is required in bearer mode' "$work/error"

ruby -ryaml -rjson - "$work" <<'RUBY'
work = ARGV.fetch(0)
mount = "/var/run/kbengine-auth"
auth_args = ["--token-file=#{mount}/token"]

def check(condition, name, message)
  abort "#{name}: #{message}" unless condition
end

%w[helm helm-public helm-s3 base ci ci-demo ci-negative].each do |name|
  documents = YAML.load_stream(File.read(File.join(work, "#{name}.yaml")))
  deployment = documents.find { |doc| doc["kind"] == "Deployment" }
  pod = deployment.fetch("spec").fetch("template").fetch("spec")
  engine = pod.fetch("containers").find { |container| container["name"] == "kbengine" }
  args = engine.fetch("args")
  volumes = pod.fetch("volumes")
  mounts = engine.fetch("volumeMounts")
  token_args = args.grep(/\A--token-file(?:=|\z)/)
  secret_volumes = volumes.select { |volume| volume.key?("secret") }
  token_mounts = mounts.select do |volume|
    volume["name"] == "bearer-token" || volume["mountPath"] == mount
  end
  monitor = documents.find { |doc| doc["kind"] == "ServiceMonitor" }
  authorization = monitor&.dig("spec", "endpoints", 0, "authorization")
  secret_name = name == "helm-s3" ? "custom-auth" : "kbengine-auth"
  public_mode = %w[helm-public ci-demo ci-negative].include?(name)

  check(args.include?("--allow-open"), name, "container bind needs --allow-open")
  check(documents.none? { |doc| doc["kind"] == "Secret" }, name, "render must use an existing Secret")
  check(engine.dig("livenessProbe", "httpGet", "path") == "/healthz", name, "wrong liveness path")
  check(engine.dig("readinessProbe", "httpGet", "path") == "/readyz", name, "wrong readiness path")

  if public_mode
    check(token_args.empty? && secret_volumes.empty? && token_mounts.empty?,
          name, "public deployment must have no token argument, mount or Secret volume")
  else
    check(token_args == auth_args, name, "wrong token file argument")
    check(pod.dig("securityContext", "fsGroup") == 65532, name, "wrong Secret volume group")
    check(secret_volumes.size == 1 && secret_volumes.first["name"] == "bearer-token",
          name, "expected one token Secret volume")
    secret = secret_volumes.first.fetch("secret")
    check(secret["secretName"] == secret_name && secret["optional"] != true &&
          secret["defaultMode"] == 0o440 && secret["items"] == [{ "key" => "token", "path" => "token" }],
          name, "expected only the required token key with mode 0440")
    check(token_mounts == [{ "name" => "bearer-token", "mountPath" => mount, "readOnly" => true }],
          name, "expected read-only token mount")
  end

  case name
  when "helm-s3"
    check(authorization == { "type" => "Bearer", "credentials" => { "name" => secret_name, "key" => "token" } },
          name, "ServiceMonitor must use the configured token")
    fetcher = pod.fetch("initContainers").find { |container| container["name"] == "fetch-catalog" }
    check(fetcher.fetch("volumeMounts").none? { |volume| volume["name"] == "bearer-token" },
          name, "S3 fetcher must not mount the bearer token")
  when "helm-public"
    check(monitor && authorization.nil?, name, "public ServiceMonitor must omit credentials")
  when "ci-negative"
    catalog = documents.find { |doc| doc["kind"] == "ConfigMap" }
    check(JSON.parse(catalog.fetch("data").fetch("catalog.json")).dig("meta", "categories").is_a?(Array),
          name, "readiness fixture must have malformed categories")
  end
  puts "#{name}: OK"
end
RUBY
