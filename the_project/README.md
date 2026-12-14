### Steps

- `k3d cluster create --agents 2 -p 8081:80@loadbalancer --port 8082:30080@agent:0 --k3s-arg '--disable=traefik@server:0'`
- `kubectl apply --server-side -f https://github.com/envoyproxy/gateway/releases/latest/download/install.yaml`
- `kubectl config use-context k3d-k3s-default`
- `docker exec k3d-k3s-default-agent-0 mkdir -p /tmp/kube`
- `docker build -t the_project ./app/`
- `k3d image import the_project`
- `docker build -t backend ./backend/`
- `k3d image import backend`
- `docker build -t broadcaster ./broadcaster/`
- `k3d image import broadcaster`
- `kubectl apply -f manifests/`
- `kubectl logs -f <pod-name>`
- Make sure shared resources are applied from root directory `kubectl apply -f shared/`
- Access from `http://localhost:8081/`


## Logs from wiki todo cronjob
![logs](./image.png)