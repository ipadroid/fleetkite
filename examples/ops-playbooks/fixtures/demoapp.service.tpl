[Unit]
Description=FleetKite Ops Demo Service ({{ app_name }})
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=/opt/demoapp
ExecStart=/usr/bin/python3 -m http.server {{ app_port | default('19090') }} --bind 0.0.0.0
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
