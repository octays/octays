"""Run after make head. Exercise two clusters and namespace-only RBAC against local HTTP fixtures."""

import json
import os
import subprocess
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import parse_qs, urlsplit
from threading import Thread


class Cluster(BaseHTTPRequestHandler):
    def json_response(self, status, obj):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())

    def do_POST(self):
        route = urlsplit(self.path).path
        obj = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        meta = obj["metadata"]
        if route == "/apis/apps/v1/namespaces/qa/deployments":
            assert meta["name"] == "demo-web" and meta["namespace"] == "qa"
            assert obj["spec"]["template"]["spec"]["containers"][0]["image"] == "example.invalid/web:1"
            assert obj["spec"]["template"]["metadata"]["labels"] == obj["spec"]["selector"]["matchLabels"]
            self.server.extra_deployment = obj
        elif route == "/api/v1/namespaces/qa/configmaps":
            assert meta["name"] == "fixture-settings" and obj["data"]["color"] == "blue"
            assert not getattr(self.server, "configmap_created", False), "retry resubmitted a successful document"
            self.server.configmap_created = True
        elif route == "/api/v1/namespaces":
            assert meta["name"] == "fixture-ns" and not meta.get("namespace")
            if not getattr(self.server, "namespace_attempted", False):
                self.server.namespace_attempted = True
                self.json_response(403, {"apiVersion":"v1","kind":"Status","status":"Failure","reason":"Forbidden","code":403,"message":"namespace create denied"})
                return
            self.server.namespace_created = True
        else:
            self.send_error(404)
            return
        self.json_response(201, obj)

    def do_PUT(self):
        assert urlsplit(self.path).path == "/apis/apps/v1/namespaces/qa/deployments/billing-api"
        obj = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert obj["metadata"]["resourceVersion"] == "7" and obj["metadata"]["uid"] == "billing-uid"
        assert obj["spec"]["replicas"] == 3 and obj["metadata"]["annotations"]["preserve"] == "yes"
        self.server.replicas = 3
        self.json_response(200, obj)

    def do_GET(self):
        route = self.path.split("?", 1)[0]
        if route.startswith("/k8s/clusters/c-fixture/"):
            route = route.removeprefix("/k8s/clusters/c-fixture")
            if route == "/v1/namespaces":
                self.json_response(200, {"data": [{"id":"project-team","metadata":{"name":"project-team"}}]})
                return
            if route == "/api/v1/namespaces/project-team/pods":
                self.json_response(200, {"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"namespace":"project-team","name":"rancher-worker"}}]})
                return
            if route in ("/api/v1/pods", "/api/v1/namespaces/default/pods"):
                self.json_response(403, {"apiVersion":"v1","kind":"Status","reason":"Forbidden","code":403})
                return
        if route in ("/api/v1/namespaces/qa/pods", "/api/v1/namespaces", "/apis/apps/v1/deployments"):
            status, body = 403, {
                "apiVersion": "v1", "kind": "Status", "status": "Failure",
                "code": 403, "reason": "Forbidden", "message": "pod list denied",
            }
        elif route == "/apis/apps/v1/namespaces/qa/replicasets":
            status, body = 403, {
                "apiVersion": "v1", "kind": "Status", "status": "Failure",
                "code": 403, "reason": "Forbidden", "message": "replica set list denied",
            }
        elif route == "/apis/apps/v1/namespaces/qa/deployments/billing-api":
            status, body = 200, {"apiVersion":"apps/v1","kind":"Deployment","metadata":{
                "name":"billing-api","namespace":"qa","uid":"billing-uid","resourceVersion":"7","annotations":{"preserve":"yes"}
            },"spec":{"replicas":2}, "status":{"readyReplicas":1}}
        elif route == "/apis/apps/v1/namespaces/qa/deployments":
            status, body = 200, {
                "apiVersion": "apps/v1", "kind": "DeploymentList",
                "items": [{
                    "metadata": {"name": "billing-api", "uid":"billing-uid", "namespace":"qa"}, "spec": {"replicas": getattr(self.server,"replicas",2)},
                    "status": {"readyReplicas": 1},
                }],
            }
            if hasattr(self.server,"extra_deployment"):
                body["items"].append(self.server.extra_deployment)
        elif route == "/api/v1/namespaces/qa/services":
            status, body = 200, {"apiVersion": "v1", "kind": "ServiceList", "items": []}
        else:
            self.send_error(404)
            return
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())


class Staging(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/api/v1/namespaces/team-b/pods/staging-worker/log" and parse_qs(url.query).get("container") == ["sidecar"]:
            query = parse_qs(url.query)
            if query.get("follow") != ["true"] and query.get("previous") != ["true"]:
                self.send_error(400, "Expected live or previous logs")
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            if query.get("follow") == ["true"]:
                self.wfile.write(b"live sidecar output\n")
                self.wfile.flush()
                # Leave the response open until the UI stops following.
                self.connection.settimeout(10)
                try:
                    self.connection.recv(1)
                except TimeoutError:
                    pass
                return
            self.wfile.write(b"previous sidecar output")
            return
        controllers = {
            "/apis/apps/v1/namespaces/team-b/deployments": ("Deployment", "worker", "deployment-b", None),
            "/apis/apps/v1/namespaces/team-b/replicasets": ("ReplicaSet", "worker-rs", "rs-b", "deployment-b"),
        }
        if url.path in controllers:
            kind, name, uid, parent = controllers[url.path]
            meta = {"name":name, "uid":uid, "namespace":"team-b"}
            if parent:
                meta["ownerReferences"] = [{"apiVersion":"apps/v1","kind":"Deployment","name":"worker","uid":parent,"controller":True}]
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps({"apiVersion":"apps/v1","kind":kind+"List","items":[{"metadata":meta}]}).encode())
            return
        if url.path == "/api/v1/nodes":
            self.send_response(200)
            self.send_header("Content-Type","application/json")
            self.end_headers()
            self.wfile.write(json.dumps({"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"name":"worker-node","uid":"node-uid"}}]}).encode())
            return
        if url.path == "/api/v1/namespaces":
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps({"apiVersion":"v1","kind":"NamespaceList","items":[{"metadata":{"name":ns}} for ns in ("team-a","team-b")]}).encode())
            return
        if url.path not in ("/api/v1/pods","/api/v1/namespaces/team-a/pods","/api/v1/namespaces/team-b/pods"):
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps({
            "apiVersion": "v1", "kind": "PodList",
            "items": [{"metadata": {"name": "staging-worker", "namespace": ns, "uid":ns+"-pod", "ownerReferences":[{"apiVersion":"apps/v1", "kind":"ReplicaSet", "name":"worker-rs","uid":"rs-b" if ns=="team-b" else "rs-a","controller":True}]}, "spec": {"containers": [{"name": "app"}, {"name": "sidecar"}]}, "status": {"phase": "Running"}} for ns in (("team-a","team-b") if url.path == "/api/v1/pods" else [url.path.split("/")[4]])],
        }).encode())


def main():
    driver = Path(__file__).resolve().parents[1] / "headless_drive.py"
    with (
        TemporaryDirectory() as tmp,
        ThreadingHTTPServer(("127.0.0.1", 0), Cluster) as server,
        ThreadingHTTPServer(("127.0.0.1", 0), Staging) as staging,
    ):
        Thread(target=server.serve_forever, daemon=True).start()
        Thread(target=staging.serve_forever, daemon=True).start()
        root = Path(tmp)
        # Viva's simulated system keychain is process-local. Supply the same
        # temporary FileKeystore across the two independent UI processes.
        data_dir = root / "home" / "octays-data"
        data_dir.mkdir(parents=True)
        key = data_dir / "vault.key"
        key.touch(mode=0o600)
        key.write_text(os.urandom(32).hex(), encoding="ascii")
        config = root / "kubeconfig"
        config.write_text(f"""apiVersion: v1
kind: Config
clusters:
- name: local-test
  cluster:
    server: http://127.0.0.1:{server.server_port}
- name: staging-api
  cluster:
    server: http://127.0.0.1:{staging.server_port}
contexts:
- name: staging
  context:
    cluster: staging-api
    namespace: team-b
- name: limited
  context:
    cluster: local-test
    namespace: qa
current-context: limited
""", encoding="utf-8")
        scenario = root / "scenario.txt"
        name_at_limit = "界" * 127 + "🚀"
        scenario.write_text(f"""click "Kubernetes"
click "Add cluster"
click "Bearer Token"
expect text "Choose token file"
click "Cluster name"
type {name_at_limit}overflow
expect editor "{name_at_limit}"
click textfield:Namespace
key cmd+a
clip {"n" * 64}
key cmd+v
expect editor "{"n" * 63}"
click "Save cluster"
waitfor "Enter an HTTPS API server URL" 3000
click "Cancel"
click "Add cluster"
click "Name contexts…"
expect exists "Display name · limited" within 5000
click "Display name · limited"
clip {name_at_limit}overflow
key cmd+v
expect editor "{name_at_limit}"
key cmd+a
type QA operations
click "Import clusters"
waitfor "pod list denied" 5000
click "Resource"
click "Deployments"
waitfor "billing-api" 5000
click "billing-api"
waitfor "replica set list denied" 5000
expect text "1/2"
click "staging"
waitfor "staging-worker" 5000
expect no-text "billing-api"
click "Cluster"
click "Nodes"
waitfor "worker-node" 5000
click "worker-node"
waitfor "team-b/staging-worker" 5000
rightclick "team-b/staging-worker"
click "Previous logs"
click "sidecar"
waitfor "previous sidecar output" 5000
click "worker-node"
expect no-text "team-b/staging-worker"
click "Namespaces"
waitfor "team-b" 5000
click "team-b"
waitfor "Deployments" 5000
click "Deployments"
waitfor "team-b/worker" 5000
click "team-b/worker"
waitfor "team-b/staging-worker" 5000
click "team-b"
expect no-text "team-b/staging-worker"
click "Workloads"
waitfor "Deployment · worker" 5000
expect no-text "staging-worker"
click "Deployment · worker"
waitfor "staging-worker" 5000
click "Deployment · worker"
expect no-text "staging-worker"
click "Resource"
click "Deployments"
waitfor "worker" 5000
expect no-text "staging-worker"
click "worker"
waitfor "staging-worker" 5000
rightclick "staging-worker"
click "Previous logs"
click "sidecar"
waitfor "previous sidecar output" 5000
expect text "Previous logs  ·  Snapshot"
rightclick "staging-worker"
click "Follow logs"
click "sidecar"
waitfor "live sidecar output" 5000
click "Stop following"
expect text "Log stream ended"
expect text "live sidecar output"
click "worker"
expect no-text "staging-worker"
click "Resource"
click "Pods"
waitfor "staging-worker" 5000
click "Namespace"
waitfor "team-a" 5000
click "All namespaces"
waitfor "team-b/staging-worker" 5000
expect text "team-a/staging-worker"
rightclick "team-b/staging-worker"
expect no-text "Current logs"
expect text "Follow logs"
click "Previous logs"
waitfor "sidecar" 3000
click "sidecar"
waitfor "previous sidecar output" 5000
expect text "Upload"
expect text "Download"
expect no-text "Current logs"
click "QA operations"
waitfor "billing-api" 5000
expect no-text "staging-worker"
expect text "1/2"
click "Namespace"
click "All namespaces"
waitfor "qa/billing-api" 5000
click "Namespace"
click "qa"
click "Networking"
waitfor "No matching resources in this namespace." 5000
click "Workloads"
waitfor "Deployment · billing-api" 5000
click "Resource"
click "Pods"
waitfor "pod list denied" 5000
expect text "Get by name"
click "Helm apps"
waitfor "qa/test-release" 5000
click "Chart catalog"
click "Chart"
waitfor "fixture/demo" 5000
click "fixture/demo"
click "Release name"
type {"r" * 54}
expect editor "{"r" * 53}"
key cmd+a
type demo-release
click "Install chart"
waitfor "qa/demo-release · Completed." 5000
click "Upgrade release"
waitfor "qa/demo-release · Completed." 5000
click "Repositories"
waitfor "https://fixture.invalid/charts" 5000
click "Refresh chart index"
waitfor "Refresh chart index · Completed." 5000
click "Workloads"
waitfor "Deployment · billing-api" 5000
""", encoding="utf-8")
        # Verify Helm commands at the process boundary without deploying a chart.
        helm = root / "helm"
        helm.write_text("""#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
if args[:2] == ["search", "repo"]:
    print(json.dumps([{"name":"fixture/demo","version":"1.2.3","description":"Demo chart"}]))
elif args[0] == "list":
    assert "current-context: limited" in Path(os.environ["KUBECONFIG"]).read_text()
    assert args[-2:] == ["--namespace","qa"]
    print(json.dumps([{"name":"test-release","namespace":"qa","chart":"demo-1.2.3","status":"deployed"}]))
elif args[:2] == ["repo","list"]:
    print(json.dumps([{"name":"fixture","url":"https://fixture.invalid/charts"}]))
elif args == ["repo","update"]:
    pass
elif args[0] in ("install","upgrade") and args[1:] == ["demo-release","fixture/demo","--version","1.2.3","--namespace","qa"]:
    assert "current-context: limited" in Path(os.environ["KUBECONFIG"]).read_text()
else:
    sys.exit("unexpected arguments: " + repr(args))
""", encoding="utf-8")
        helm.chmod(0o700)
        env = dict(os.environ, KUBECONFIG=str(config), OCTAYS_LANG="en",
                   PATH=str(root) + os.pathsep + os.environ["PATH"])
        try:
            command = [sys.executable, driver, "--fail-fast", root / "home", scenario]
            result = subprocess.run(command, env=env)
            if result.returncode:
                return result.returncode
            # Reopen the same app data with a different default. Saved profiles
            # must connect using the saved snapshots after removal of the source.
            config.unlink()
            env["KUBECONFIG"] = str(root / "different-default")
            scenario.write_text('''click "Kubernetes"
click "staging"
waitfor "team-b/staging-worker" 5000
click "Cluster actions"
click "Remove from workspace"
expect absent button:staging
click "Resource"
click "Deployments"
waitfor "billing-api" 5000
''', encoding="utf-8")
            manifest = root / "objects.yaml"
            manifest.write_text("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: fixture-settings}\ndata: {color: blue}\n---\napiVersion: v1\nkind: Namespace\nmetadata: {name: fixture-ns}\n", encoding="utf-8")
            pasted = json.dumps({
                "apiVersion": "v1", "kind": "Config", "current-context": "pasted-qa",
                "clusters": [{"name": "fixture", "cluster": {"server": f"http://127.0.0.1:{server.server_port}"}}],
                "contexts": [{"name": "pasted-qa", "context": {"cluster": "fixture", "namespace": "qa"}}],
            })
            downstream = json.loads(pasted)
            downstream["clusters"][0]["cluster"]["server"] += "/k8s/clusters/c-fixture"
            del downstream["contexts"][0]["context"]["namespace"]
            with scenario.open("a",encoding="utf-8") as steps:
                steps.write(f"""rightclick "billing-api"
click "Edit resource"
waitfor "Import YAML file" 5000
expect absent button:Form
click "YAML"
expect editor contains "replicas: 2"
expect editor contains "billing-uid"
key cmd+a
clip {{apiVersion: apps/v1, kind: Deployment, metadata: {{name: billing-api, namespace: qa, uid: billing-uid, resourceVersion: '7', annotations: {{preserve: 'yes'}}}}, spec: {{replicas: 3}}}}
key cmd+v
click "Review changes"
waitfor "Save changes" 5000
click "Save changes"
waitfor "1/3" 5000
click "Create resource"
click "YAML"
expect editor contains "kind: Deployment"
expect editor contains "namespace: qa"
key cmd+a
clip {{apiVersion: apps/v1, kind: Deployment, metadata: {{name: demo-web}}, spec: {{selector: {{matchLabels: {{app: demo-web}}}}, template: {{metadata: {{labels: {{app: demo-web}}}}, spec: {{containers: [{{name: web, image: 'example.invalid/web:1'}}]}}}}}}}}
key cmd+v
click "Review changes"
waitfor "Deployment   qa/demo-web" 5000
click "Create"
waitfor "0/1" 5000
expect text "demo-web"
click "Create resource"
openfiles {manifest}
click "Import YAML file"
click "Review changes"
waitfor "ConfigMap   qa/fixture-settings" 5000
expect text "Namespace   fixture-ns"
click "Create"
waitfor "Successfully created 1." 5000
expect text "namespace create denied"
click "Review changes"
waitfor "Namespace   fixture-ns" 5000
expect no-text "ConfigMap   qa/fixture-settings"
click "Create"
waitfor "Saved successfully (1)." 5000
click "Add cluster"
click "Enter kubeconfig"
click "Kubeconfig YAML"
clip {pasted}
key cmd+v
click "Display name"
type QA lab
click "Import clusters"
waitfor "QA lab" 5000
waitfor "pod list denied" 5000
click "Cluster actions"
click "Edit connection"
click "Kubeconfig YAML"
key cmd+a
clip {json.dumps(downstream)}
key cmd+v
click "Display name"
key cmd+a
type Project cluster
click "Save changes"
waitfor "Project cluster" 5000
waitfor "project-team/rancher-worker" 5000
click "Namespace"
expect exists option:project-team within 5000
click option:project-team
waitfor "rancher-worker" 5000
""")
            result = subprocess.run(command, env=env)
            if result.returncode == 0:
                assert getattr(server, "namespace_created", False)
            return result.returncode
        finally:
            server.shutdown()
            staging.shutdown()


if __name__ == "__main__":
    sys.exit(main())
