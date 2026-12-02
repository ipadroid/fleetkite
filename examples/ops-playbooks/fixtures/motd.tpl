================================================================================
  FleetKite Standard Managed Host
  Host: {{ inventory_hostname }}
  OS  : {{ fleetkite_os_family }} (Kernel: {{ fleetkite_kernel }})
  Role: {{ server_role | default('Worker') }}
  Access strictly monitored and authorized personnel only.
================================================================================
