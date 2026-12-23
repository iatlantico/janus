# Janus

Janus uses [Verifiable Credentials](https://www.w3.org/TR/vc-data-model/) to add a new security layer over IoT devices and MQTT brokers. Providing a way to deploy and manage Aries agents on Iot Devices Through a CLI and ACA-py agents.

A Credential is issued to the IoT device with a list of sensors it is allowed to export data and a presentation proof of this credential is required before every sensor data transmission to the broker.

![A two pieces diagram. The first shows an IoT device sending sensor information directly to Dojot MQTT broker, while the second shows Janus issuing credentials and running presentation proof validations with the IoT device, registering DiDs, credentials and verifying presentations with an Indy blockchain and sending the sensor information to Dojot MQTT broker](./docs/diagram.png)

## Table of Contents

1. [Janus](#Janus)
2. [Workflow](#Workflow)
3. [Usage](#Usage)
    1. [Getting janus-cli](#Get-janus-cli)
    2. [Issuer and Controller](#Deploy-an-issuer-agent-and-janus-controller)
    3. [Single Holder](#Deploy-a-holder-agent-on-IoT-device)
    4. [Multiple holders](#Deploy-multiple-hosts-by-config-file)
4. [Development](#Development)
## Workflow

The main workflow is based on three steps. The manual deploy of the agents using the CLI, the device provisioning, where the credentials will be issued and the sensor measurement with presentation proofs where the data is sent to the MQTT broker.

```mermaid
sequenceDiagram
    title: Full process
    autonumber

    participant user as janus-cli

    participant janus as janus-controller
    participant server as server-agent
    participant rasp as rasp-agent

    user ->> server: Deploy janus-issuer
    server -->> janus: Done
    user ->>+ rasp: Deploy janus-holder
    rasp -->>- janus: Done
    user ->> janus: Ask for device provision
    janus ->> server: Ask for an invitation
    server -->> janus: Created
    janus ->> rasp: Send invitation
    rasp -->> janus: Accepted
    janus ->>  rasp: Issue credential with permissions
    rasp -->> janus: Done
    janus -->> user: Done

    loop every x seconds
        janus ->> rasp: Ask for sensor measurements
        rasp -->> janus: Sent

        loop for each sensor
            janus ->> rasp: Ask for a presentation-proof with the sensor type
            rasp -->> janus: Sent
            janus ->> server: Validate presentation-proof
            server -->> janus: Validated
        end

        janus ->> janus: Send validated sensor measurements to the broker
    end
```
## Usage

For more details about usage, such as the deployment of Sensor Collectors on the IoT device, and how to run our target MQTT broker, Dojot, see our [Usage](./docs/usage.md) doc.

> _**Important**_: Having Docker either in the host machine and IoT device is the only installation requirement of Janus. The host machine needs Docker Compose 2.20.2 or newer, and Git to download the project.

### Get janus-cli

> _**Important**_: Don't use the v1.0.0 binaries from the releases page. They don't work with current Docker Compose, and the controller image they deploy can't issue credentials anymore.

Download the project and build the CLI with Docker, there is no need to install Go:

```
git clone https://github.com/iatlantico/janus.git
cd janus
```

Windows, on PowerShell:

```powershell
docker run --rm -v "${PWD}:/src" -w /src -e GOOS=windows -e CGO_ENABLED=0 golang:1.26-alpine sh -c "go generate ./... && go build -buildvcs=false -o bin/janus-cli.exe ./src/janus-cli"
```

Linux (for Mac, use `GOOS=darwin`):

```bash
docker run --rm -v "$PWD:/src" -w /src -e GOOS=linux -e CGO_ENABLED=0 golang:1.26-alpine sh -c "go generate ./... && go build -buildvcs=false -o bin/janus-cli ./src/janus-cli"
```

The next examples use `janus-cli`. Replace it with `.\bin\janus-cli.exe` on Windows, or `./bin/janus-cli` on Linux and Mac.

### Deploy an issuer agent and janus-controller

```cmd
janus-cli deploy issuer 
```

While the controller image is not published, a `denied` warning is expected. Docker Compose builds the image right after it, so the first deploy takes longer.

The CLI detects the ip of the host machine, which the IoT devices must be able to reach. If it picks the wrong one, for example because of a VPN or WSL, pass the ip of your network adapter to the command. On Windows:
    
``` powershell
ipconfig
```

Pick the **IPv4** of the wifi network adapter and pass it to the flag agent-ip

```cmd
janus-cli deploy issuer --agent-ip 192.168.0.1
```

If the port 8081 is already in use, choose another one with the flag controller-port.


### Deploy a holder agent on IoT device

> _**Note:**_ A previously configured [SSH key authentication](https://www.digitalocean.com/community/tutorials/how-to-set-up-ssh-keys-2) between the host and IoT device is required for this step. 

```cmd
janus-cli deploy holder -H pi@192.168.0.1
``` 

```http
POST http://localhost:8081/provision HTTP/1.1
content-type: application/json

    {
        "deviceHostName": "pi@192.168.0.6",
        "permissions": ["temperature", "humidity"],
        "brokerIp": "192.168.0.12",
        "brokerUsername": "admin:e72928",
        "brokerPassword": "admin"
    }
```

### Deploy multiple hosts by config file

```yaml

default: # Default values will be set on agents blank fields.
  sensors:
  - temperature
  - humidity
  broker:
    ip: "127.0.0.1"
    username: "admin"
    password: "admin"
agents:
  - hostname: pi@192.168.0.1
    sensors:
      - humidity
    broker:
      id: "800a9f"
  - hostname: pi@192.168.0.2
    broker:
      id: "e72928"
```

```cmd
janus-cli deploy holder -F ./agents.yaml -p
```
> -p refers to auto-provisioning if the janus-controller is already running 

### Need more help using it? 
For more details about the CLI use -h flag to get some help:

```cmd
janus-cli -h
janus-cli deploy -h
```
## Development

Janus was developed using go 1.25, Docker 20.10.24 and relies over ACA-py agents and docker automation. For diagrams and more details about the implementation, check [here](./docs/implementation.md).

The issuer deploy requires Docker Compose 2.20.2 or newer. If the controller image can't be pulled, Docker Compose builds it from the version tag on GitHub, so the first deploy takes longer.

Before starting working it's required to run 	``` go generate ./... ``` so the docker files will be copied to the corresponding directories, required for the docker automation.

For building the application use Make with the command ```make build-cli```. This will generate binaries for Linux, Mac and Windows on /bin folder.

### Releasing a new version

1. Set the new version on the controller of `docker/docker-compose.yml`, both on the image, for example `ghcr.io/iatlantico/janus-controller:1.1.0`, and on the tag of the build context, `v1.1.0`, and merge it to `main`.
2. Create and push the matching tag, for example `v1.1.0`. The `Publish controller image` workflow runs the tests and publishes the image.
3. Run `go generate ./...` and `make build-cli`, and attach the binaries to the release. The image version is embedded on the CLI, so older binaries keep deploying the older image.
