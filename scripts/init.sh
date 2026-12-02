#!/bin/bash
# Example initialization script for fleetkite

set -e

echo "=== Starting system initialization ==="
echo "Hostname: $(hostname)"
echo "Timestamp: $(date)"
echo "User: $(whoami)"

# Update package list (example)
echo "Updating package information..."
# apt-get update -qq || yum check-update -q || true

# Create some directories
echo "Creating application directories..."
mkdir -p /opt/app/logs
mkdir -p /opt/app/data

# Set permissions
echo "Setting permissions..."
chmod 755 /opt/app
chmod 777 /opt/app/logs
chmod 777 /opt/app/data

# Create a simple status file
cat > /opt/app/status.txt << EOF
Initialized: $(date)
Host: $(hostname)
User: $(whoami)
EOF

echo "=== Initialization complete ==="
echo "Status file created at /opt/app/status.txt"