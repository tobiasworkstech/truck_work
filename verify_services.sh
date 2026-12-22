#!/bin/bash

echo "Testing Docker Compose Services..."
echo "-----------------------------------"

check_endpoint() {
  local name=$1
  local url=$2
  
  # Check if curl succeeds and returns any response code
  response=$(curl -s -o /dev/null -w "%{http_code}" "$url")
  if [ "$response" = "200" ] || [ "$response" = "401" ] || [ "$response" = "404" ] || [ "$response" = "302" ]; then
    echo "✅ $name is reachable ($url)"
  else
    echo "❌ $name is NOT reachable or returned error ($url)"
  fi
}

check_tcp() {
  local name=$1
  local port=$2
  if nc -z localhost $port 2>/dev/null; then
    echo "✅ $name is accepting connections on port $port"
  else
    echo "❌ $name is NOT accepting connections on port $port"
  fi
}

# TCP Services
check_tcp "Postgres" 5432

# HTTP Services
check_endpoint "NATS" "http://localhost:8222/healthz"
check_endpoint "Keycloak" "http://localhost:8080/health/ready"
check_endpoint "Minio" "http://localhost:9000/minio/health/live"
check_endpoint "Prometheus" "http://localhost:9090/-/healthy"
check_endpoint "Loki" "http://localhost:3100/ready"
check_endpoint "Grafana" "http://localhost:3000/api/health"
check_endpoint "Tracking Service" "http://localhost:8083/healthz"

echo "-----------------------------------"
echo "Docker Compose Container Status:"
docker compose ps
