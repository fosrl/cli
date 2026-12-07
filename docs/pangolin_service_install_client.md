## pangolin service install client

Install and start the client background service

### Synopsis

Install a background service for this machine client, then start it
immediately.

Intended for machine clients (--id/--secret), which don't have an
interactively logged-in user to restart them. The service runs
'pangolin up client --attach' on every platform (on Windows inside the
service process itself).

```
pangolin service install client [flags]
```

### Options

```
      --endpoint string   Pangolin server endpoint
  -h, --help              help for client
      --id string         Client ID
      --org string        Organization ID
      --secret string     Client secret
```

### SEE ALSO

* [pangolin service install](pangolin_service_install.md)	 - Install and start a background service

