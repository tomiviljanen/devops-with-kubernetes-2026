### Steps

- Use your own google cloud account for this and make sure to create a project and a cluster and a repository for images
- `docker build -t theproject ./app/`
- `docker tag theproject <gcr-tag>`
- `docker push <gcr-tag>`
- `docker build -t backend ./backend/`
- `docker tag backend <gcr-tag>`
- `docker push <gcr-tag>`
- `kubectl apply -k .`
- `kubectl get gateway -n project my-gateway`
- Access from given ip