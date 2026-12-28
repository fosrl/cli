## pangolin up client

Start a client connection

### Synopsis

Bring up a client tunneled connection.

On Windows, only machine clients are supported: --id, --secret, and
--endpoint must all be passed explicitly. Interactive login isn't
supported - use the desktop app for that. Without --attach, instead of a
background process this installs the same service 'pangolin service
install client' would, with the settings resolved for this run, tails its
logs, and removes the service again when you press Ctrl+C. --attach only
works under that service: olm creates its tunnel interface only inside a
Windows service.

```
pangolin up client [flags]
```

### Options

```
      --attach                       Run in attached (foreground) mode, (default: detached (background) mode)
      --disable-jit                  Connect to every site when the tunnel comes up instead of one at a time on first use. Use this for batch work across many sites; by default the server connects sites just in time once a client has more sites than the organization's limit (default false)
      --disable-relay                Disable relay connections (default false)
      --endpoint string              Client endpoint (required if not logged in)
      --exit-node NICE-ID            Exit node NICE-ID to route all traffic through for this connection, overriding the exit node saved by 'pangolin select exit-node'. Requires being logged in
      --exit-node-resource-id int    ID of the exit node resource the --exit-node-site-ids belong to, so changes to that resource are applied while connected
      --exit-node-site-ids ints      Site IDs to route all traffic through as an exit node (default: the exit node saved by 'pangolin select exit-node', if any). Requires --exit-node-resource-id
      --exit-node-takes-precedence   Do not add routes or resolve aliases for individual resources, so all traffic is sent through the exit node instead of directly to resources (default false)
  -h, --help                         help for client
      --holepunch                    Enable holepunching (default true)
      --http-addr string             HTTP address for API server
      --id string                    Client ID (optional, will use user info if not provided)
      --interface-name name          Interface name (default "pangolin")
      --log-level string             Log level (default "info")
      --match-domains stringArray    Match and route names: the names Pangolin should look up, as comma-separated patterns (e.g. '*.corp.internal'). A name that doesn't match any of them skips Pangolin and goes to the system's DNS servers. Names are checked in order and the first match is used; * matches any characters, so '*.corp.internal' matches vpn.corp.internal but not corp.internal itself, and ? matches exactly one character, so 'host-0?.corp.internal' matches host-01.corp.internal but not host-10.corp.internal. To give a name its own DNS servers, pass a JSON array instead, e.g. '[{"domain":"*.corp.internal","servers":["10.0.0.53","10.0.0.54"],"tunnel":true}]'. A name with no servers uses the upstream DNS servers. "tunnel": true sends lookups to the name's servers through the tunnel, so it needs at least one server, and those servers must be IPv4 addresses that a Pangolin resource covers; left out, the name follows --tunnel-dns (default: every name, or the value from config if set)
      --mtu int                      Maximum transmission unit (default 1280)
      --netstack-dns server          DNS server to use for Netstack. This handles DNS resolution outside of the upstream servers.
      --org string                   Organization ID (default: selected organization if logged in)
      --override-dns                 When enabled, the client uses custom DNS servers to resolve internal resources and aliases. This overrides your system's default DNS settings. Queries that cannot be resolved as a Pangolin resource will be forwarded to your configured Upstream DNS Server. (default true)
      --ping-interval interval       Ping interval (default 5s)
      --ping-timeout timeout         Ping timeout (default 5s)
      --prefer-local-routes          Add tunnel routes with a high metric so overlapping local/connected routes take precedence (default false)
      --secret string                Client secret (optional, will use user info if not provided)
      --silent                       Disable TUI and run silently when detached
      --subnet-router                Enable this client to act as a subnet router: traffic forwarded from the local network is NATed to this client's own tunnel IP before going out over the tunnel. Linux only, requires CAP_NET_ADMIN. (default false)
      --tls-client-cert path         TLS client certificate path
      --tunnel-dns                   When enabled, DNS queries are routed through the tunnel for remote resolution. To ensure queries are tunneled correctly, you must define the DNS server as a Pangolin resource and enter its address as an Upstream DNS Server.
      --upstream-dns strings         List of DNS servers to use for external DNS resolution if overriding system DNS
```

### SEE ALSO

* [pangolin up](pangolin_up.md)	 - Start a connection

