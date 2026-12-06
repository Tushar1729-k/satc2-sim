# satc2-sim

Satellite C2 ground station simulator built with Go, gRPC/Protobuf, and React. Uses Anduril Lattice SDK types as the data model.

## Quick Start

```bash
make run
```

Opens the web UI at http://localhost:5173/ with live telemetry from a simulated LEO satellite.

## Architecture

```
Satellite ──gRPC LatticeLink──→ Ground Server ──WebSocket──→ Browser
  (Lattice Entity JSON)           (Lattice Task JSON)
```

- **satellite/** — Simulated satellite: orbital mechanics (SGP4-like), power/thermal models, payload. Publishes Lattice Entity updates over gRPC.
- **server/** — Ground server: receives entity streams, manages pass windows and antenna scheduling, routes tasks, serves WebSocket to browser.
- **web/** — React + Three.js UI: 3D globe with real NASA earth texture, satellite tracking, ground station visualization, task management.

## Docker

```bash
docker compose up --build
```

## Deploying to Kubernetes (local cluster)

Requires a local cluster (minikube or kind) and kubectl.

### Using kind

```bash
kind create cluster --name satc2

# Build and load images into kind
docker compose build
kind load docker-image satc2-server:latest --name satc2
kind load docker-image satc2-satellite:latest --name satc2
kind load docker-image satc2-web:latest --name satc2

# Deploy with kustomize
kubectl apply -k deploy/k8s/

# Verify pods are running
kubectl -n satc2 get pods

# Port-forward the web UI
kubectl -n satc2 port-forward svc/satc2-web 5173:80
```

### Using minikube

```bash
minikube start

# Use minikube's Docker daemon to build images directly
eval $(minikube docker-env)
docker compose build

# Deploy
kubectl apply -k deploy/k8s/
kubectl -n satc2 get pods

# Access the UI
minikube -n satc2 service satc2-web
```

### Environment overlays

The kustomization at `deploy/k8s/` is the base. To create an overlay (e.g., staging with a different image registry):

```bash
mkdir -p deploy/k8s/overlays/staging
cat > deploy/k8s/overlays/staging/kustomization.yaml <<EOF
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../
images:
  - name: satc2-server
    newName: ghcr.io/your-org/satc2-server
    newTag: v1.0.0
  - name: satc2-satellite
    newName: ghcr.io/your-org/satc2-satellite
    newTag: v1.0.0
  - name: satc2-web
    newName: ghcr.io/your-org/satc2-web
    newTag: v1.0.0
EOF
kubectl apply -k deploy/k8s/overlays/staging/
```