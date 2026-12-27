# WhatsApp MCP

This is a self-hostable WhatsApp MCP that uses `whatsmeow` to imitate a WhatsApp Web connection.

## Features

- Reads, searches and sends WhatsApp messages from an assistant.
- Lets you hide a chat or make it read-only.
- Runs on your own server, for one or more people.

## Install

### Debian or Ubuntu

- Download the `debian` or the `ubuntu` package from the [releases](https://github.com/NadavTasher/WhatsApp-MCP/releases).
- The ports 80 and 443 must be open to the internet.

```bash
# Install the package and Docker
sudo apt install ./whatsapp-mcp_<version>_debian_all.deb

# Set the public address
sudo whatsapp-mcp setup

# Start the service, also after each reboot
sudo systemctl enable --now whatsapp-mcp

# Add a person who can sign in
sudo whatsapp-mcp add-user <name> <password>

# Show the phone and the WhatsApp state of each person
sudo whatsapp-mcp status
```

### Kubernetes

- Download `kubernetes-whatsapp-mcp-basic-auth-<version>-template.yml` from the [releases](https://github.com/NadavTasher/WhatsApp-MCP/releases).
- The cluster must have a Gateway.
- For Google sign-in, use `kubernetes-whatsapp-mcp-oauth2-proxy-<version>-template.yml`, which lists its variables at the top.

```bash
# Install the tool that fills the manifest
pipx install jinjasubst

# Fill your values in the manifest
DEPLOYMENT_HOST=<host> GATEWAY_NAME=<gateway> GATEWAY_NAMESPACE=<namespace> APPLICATION_POSTGRES_PASSWORD=<password> TEMPORAL_POSTGRES_PASSWORD=<password> jinjasubst -e -i kubernetes-whatsapp-mcp-basic-auth-<version>-template.yml -o whatsapp-mcp.yml

# Install the manifest in the cluster
kubectl apply -f whatsapp-mcp.yml

# Add a person who can sign in, it asks for the password
kubectl exec -it -n whatsapp-mcp deployment/application-basic-auth -- add-user <name>

# Show the phone and the WhatsApp state of each person
kubectl exec -n whatsapp-mcp deployment/application -- whatsapp-mcp status
```

### Development

- Run `make run`, and open `http://localhost:8080`.

## Accountability

- You use this tool at your own risk.
- You are responsible for your WhatsApp account, for the messages that your assistant sends, and for the data of the people who use your server.
- This project has no connection with WhatsApp or Meta.

## Usage of AI

AI was used to build this MCP tool, but the code was manually verified by me.
