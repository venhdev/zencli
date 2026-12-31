# DOCKER & DEVOPS SHORTCUTS

alias dps='docker ps --format "table {{.ID}}\t{{.Names}}\t{{.Status}}\t{{.Ports}}"' # Formatted list of running docker containers
alias dpa='docker ps -a --format "table {{.ID}}\t{{.Names}}\t{{.Status}}\t{{.Ports}}"' # Formatted list of all docker containers (including stopped)
alias di='docker image ls' # List local docker images
alias dv='docker volume ls' # List docker volumes
alias dl='docker logs -f --tail=100' # Follow last 100 lines of container logs
alias dx='docker exec -it' # Execute interactive command inside a container
alias dst='docker stats --no-stream' # One-shot container CPU/memory usage snapshot
alias dcu='docker compose up -d' # Start docker compose stack in detached mode
alias dcd='docker compose down' # Stop and remove docker compose stack
alias dcr='docker compose restart' # Restart docker compose stack
alias dcl='docker system prune -a' # Prune unused containers, images, and networks

# Interactive dangerous prune - requires confirmation before wiping volumes
dcl_hard() {
  echo "⚠️  WARNING: This will permanently delete ALL unused containers, networks, images, and VOLUMES."
  echo "   All local database data not mounted to a running container will be lost!"
  if command -v _confirm >/dev/null 2>&1; then
    _confirm "Are you absolutely sure you want to prune all volumes? [y/N] " || { echo "Aborted."; return 1; }
  else
    read -rp "Are you absolutely sure you want to prune all volumes? [y/N] " ans
    [[ "$ans" =~ ^[Yy]$ ]] || { echo "Aborted."; return 1; }
  fi
  docker system prune -a --volumes
}
