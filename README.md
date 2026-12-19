# Buddha-CMS Example Site API (`buddha-cms-example-api`)

Standalone domain API service for the **Zenith Medical Center** example site ([`buddha-cms-example`](https://github.com/pjlammertyn/buddha-cms-example)), providing the bilingual (`en` / `nl`) procedure cost simulator endpoints backing `<cost-simulator>`.

Why is this a separate repository?
In **Buddha-CMS**, the core `cmd/api` service handles only generic YAML-defined forms (`/api/forms/{id}`, `/api/challenge`, `/api/form-results*`, `/api/health`) backed by SQLite so the CMS engine stays domain-agnostic. Custom site-specific APIs (like a hospital procedure cost estimator) live in their own lightweight microservice alongside the site.

## Endpoints

| Method & Path | Description |
| :--- | :--- |
| `GET /api/cost-estimates/health` | JSON health check (`{"status":"ok"}`). |
| `GET /api/cost-estimates?lang=en\|nl` | Lists the bilingual procedure catalog grouped by specialism. |
| `POST /api/cost-estimates/calculate?lang=en\|nl` | Calculates an indicative out-of-pocket estimate (`procedure`, `room_type`, `insurance`). |

Language selection checks `?lang=en|nl` first and falls back to the `Accept-Language` header (defaulting to `en`).

## Running Locally

```sh
PORT=8082 go run .
```

Test it:

```sh
curl http://localhost:8082/api/cost-estimates/health
curl "http://localhost:8082/api/cost-estimates?lang=en"
```

## Reverse Proxy Integration (Nginx / Caddy / HAProxy)

Route `/api/cost-estimates*` to this container (`:8082`), while generic form routes (`/api/health`, `/api/challenge`, `/api/forms/*`) continue routing to Buddha-CMS `cmd/api` (`:8081`):

```nginx
location /api/cost-estimates {
    proxy_pass http://example-api:8082;
}
```

## License

MIT — see [LICENSE](LICENSE).
