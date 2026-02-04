# API Service

HTTP service that receives web visit events and stores them in NATS.

## Features

- Receives web visit events from JavaScript tracker
- IP geolocation lookup
- Domain validation against registered accounts
- Hit counting with monthly limits
- Publishes events to NATS JetStream

## Prerequisites

- Go 1.21+
- NATS Server with JetStream enabled
- IP geolocation database (JSON format)

## Installation

```bash
go build -o metrics-api ./cmd
```

## Configuration

Set environment variables:

```bash
export PORT="8080"
export SERVER_ID="api-1"
export LOG_LEVEL="info"

# NATS
export NATS_URL="nats://localhost:4222"
export NATS_JWT="eyJ0eXAiOiJKV1QiLC..."
export NATS_SEED="SUAM..."

# KV Buckets
export ACCOUNT_BUCKET="metrics_accounts"
export DOMAIN_BUCKET="metrics_domains"
export DOMAIN_BUCKET_93DAYS="metrics_domains93days"

# IP Database
export IPINFO_FILE="/path/to/ipinfo.json"
```

Or use a config file:

```bash
./metrics-api --config config.toml
```

## API Endpoints

### POST /webvisit

Receives web visit events from the JavaScript tracker.

**Request:**

```json
{
  "session": "abc123",
  "pageUrl": "https://example.com/page",
  "registeredDomain": "example.com",
  "browserInfo": "Mozilla/5.0...",
  "trafficSource": "direct",
  "utmParams": ["utm_source=twitter"]
}
```

**Response:**

```json
{"message": "visit registered"}
```

**Error responses:**

- `{"message": "domain not registered"}` - Domain not in system
- `{"message": "maximum hits reached"}` - Monthly limit exceeded

### GET /iplookup

Look up geolocation for an IP address.

**Request:**

```
GET /iplookup?ip=1.2.3.4
```

**Response:**

```json
{
  "country": "US",
  "country_name": "United States",
  "asn": "AS12345",
  "asn_name": "Example ISP"
}
```

## IP Geolocation Database

The API requires a JSON lines file with IP range data:

```json
{"start_ip": "1.0.0.0", "end_ip": "1.0.0.255", "country": "AU", "country_name": "Australia", "asn": "AS13335", "as_name": "Cloudflare"}
{"start_ip": "1.0.1.0", "end_ip": "1.0.1.255", "country": "CN", "country_name": "China", "asn": "AS4134", "as_name": "China Telecom"}
```

You can generate this from public sources like:
- [IP2Location LITE](https://lite.ip2location.com/)
- [MaxMind GeoLite2](https://dev.maxmind.com/geoip/geolite2-free-geolocation-data)

## NATS Integration

The API:

1. Validates domain against `metrics_domains` KV
2. Increments hit counter in `metrics_accounts` KV
3. Updates daily counter in `metrics_domains93days` KV
4. Publishes event to `metrics.webvisit.MM.YY.domain` stream

## Deployment

### Reverse Proxy

When behind nginx/caddy, the API reads client IP from:

1. `X-Real-IP` header
2. `X-Forwarded-For` header
3. Connection remote address

Example nginx config:

```nginx
location /webvisit {
    proxy_pass http://localhost:8080;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

### CORS

CORS is enabled for all origins to allow browser-based tracking.

## License

Apache 2.0 - See [LICENSE](./LICENSE)
