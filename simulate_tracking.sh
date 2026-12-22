#!/bin/bash

# Ensure we have jq installed for JSON parsing
if ! command -v jq &> /dev/null; then
    echo "Error: jq is required but not installed. Please install it (e.g., brew install jq) and try again."
    exit 1
fi

auth_code=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8081/jobs)
if [ "$auth_code" = "401" ]; then
    echo "Error: the services require sign-in, and this script sends no token. Run the stack with AUTH_ENABLED=false to use it." >&2
    exit 1
fi

echo "Fetching latest job..."
JOB_JSON=$(curl -s http://localhost:8081/jobs)
JOB_ID=$(echo "$JOB_JSON" | jq -r '.jobs[0].id')

if [ "$JOB_ID" == "null" ] || [ -z "$JOB_ID" ]; then
    echo "No jobs found. Please create a job in the Admin UI first!"
    exit 1
fi

echo "Using Job ID: $JOB_ID"

# Default driver ID used in our system seed
DRIVER_ID="22222222-2222-2222-2222-222222222222"

# Starting coordinates (e.g., downtown Chicago)
LAT=41.8781
LON=-87.6298

echo "Starting tracking simulation (Press Ctrl+C to stop)..."

# Infinite loop sending pings every 2 seconds
while true; do
  # Move the truck slightly to the North-East
  LAT=$(echo "$LAT + 0.0005" | bc)
  LON=$(echo "$LON + 0.0005" | bc)
  
  # Format the current timestamp
  TIMESTAMP=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
  
  echo "Ping: Lat=$LAT, Lon=$LON"
  
  curl -s -o /dev/null -w "HTTP Status: %{http_code}\n" -X POST http://localhost:8083/tracking/ping \
    -H "Content-Type: application/json" \
    -d '{
      "job_id": "'"$JOB_ID"'",
      "driver_id": "'"$DRIVER_ID"'",
      "latitude": '"$LAT"',
      "longitude": '"$LON"',
      "accuracy": 5.0,
      "heading": 45.0,
      "speed": 35.5,
      "pinged_at": "'"$TIMESTAMP"'"
    }'
  
  sleep 2
done
