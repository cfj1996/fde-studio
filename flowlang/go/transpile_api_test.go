package flowlang

import (
	"strings"
	"testing"
)

func assertValidGeneratedAPI(t *testing.T, apiSrc string, minEndpoints int) *APIFile {
	t.Helper()
	af, pDiags := ParseAPIFile("generated.api", apiSrc)
	if HasErrors(pDiags) || af == nil {
		t.Fatalf("ParseAPIFile failed on generated .api:\n%s\ndiags: %v", apiSrc, pDiags)
	}
	if len(af.Endpoints) < minEndpoints {
		t.Fatalf("expected >= %d endpoints, got %d:\n%s", minEndpoints, len(af.Endpoints), apiSrc)
	}
	_, cDiags := BuildCatalog(af)
	if HasErrors(cDiags) {
		t.Fatalf("BuildCatalog failed on generated .api:\n%s\ndiags: %v", apiSrc, cDiags)
	}
	return af
}

func TestTranspileToAPI_OpenAPI3_JSON(t *testing.T) {
	spec := `{
  "openapi": "3.0.3",
  "info": { "title": "Shop API", "version": "1.0.0" },
  "paths": {
    "/orders": {
      "get": {
        "operationId": "listOrders",
        "summary": "List customer orders",
        "parameters": [
          { "name": "status", "in": "query", "required": false, "schema": { "type": "string" } },
          { "name": "limit", "in": "query", "required": false, "schema": { "type": "integer" } },
          { "name": "Authorization", "in": "header", "required": true, "schema": { "type": "string" } }
        ],
        "responses": {
          "200": {
            "description": "OK",
            "content": {
              "application/json": {
                "schema": { "type": "array", "items": { "$ref": "#/components/schemas/Order" } }
              }
            }
          }
        }
      },
      "post": {
        "operationId": "createOrder",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "required": ["sku", "qty"],
                "properties": {
                  "sku": { "type": "string" },
                  "qty": { "type": "integer" },
                  "price": { "type": "number" }
                }
              }
            }
          }
        },
        "responses": {
          "201": {
            "description": "Created",
            "content": {
              "application/json": { "schema": { "$ref": "#/components/schemas/Order" } }
            }
          }
        }
      }
    },
    "/orders/{id}": {
      "delete": {
        "operationId": "deleteOrder",
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string" } }
        ],
        "responses": { "204": { "description": "No Content" } }
      }
    }
  },
  "components": {
    "schemas": {
      "Order": {
        "type": "object",
        "required": ["id", "total"],
        "properties": {
          "id": { "type": "string" },
          "total": { "type": "number" },
          "paid": { "type": "boolean" }
        }
      }
    }
  }
}`
	out1, err := TranspileToAPI("openapi", spec, "shop")
	if err != nil {
		t.Fatalf("TranspileToAPI openapi JSON failed: %v", err)
	}
	out2, err := TranspileToAPI("openapi", spec, "shop")
	if err != nil || out1 != out2 {
		t.Fatalf("TranspileToAPI is not deterministic")
	}
	af := assertValidGeneratedAPI(t, out1, 3)
	if strings.Contains(strings.ToLower(out1), "authorization") {
		t.Fatalf("sensitive Authorization header leaked into generated .api:\n%s", out1)
	}
	effects := map[string]string{}
	for _, ep := range af.Endpoints {
		effects[ep.ID] = ep.Effect
	}
	if effects["shop.listOrders"] != "read" || effects["shop.createOrder"] != "write" || effects["shop.deleteOrder"] != "destructive" {
		t.Fatalf("unexpected endpoint effects: %+v\n%s", effects, out1)
	}
}

func TestTranspileToAPI_OpenAPI3_YAML(t *testing.T) {
	yamlSpec := `
openapi: 3.0.3
info:
  title: Inventory API
  version: "1.0"
paths:
  /items/{sku}:
    get:
      operationId: getItem
      summary: Fetch single SKU
      parameters:
        - name: sku
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Item"
components:
  schemas:
    Item:
      type: object
      required:
        - sku
        - stock
      properties:
        sku:
          type: string
        stock:
          type: integer
`
	out, err := TranspileToAPI("openapi", yamlSpec, "inv")
	if err != nil {
		t.Fatalf("TranspileToAPI openapi YAML failed: %v", err)
	}
	af := assertValidGeneratedAPI(t, out, 1)
	if af.Endpoints[0].ID != "inv.getItem" || af.Endpoints[0].Path != "/items/{sku}" {
		t.Fatalf("unexpected YAML endpoint: %+v\n%s", af.Endpoints[0], out)
	}
}

func TestTranspileToAPI_HAR_StripsSensitiveHeaders(t *testing.T) {
	har := `{
  "log": {
    "version": "1.2",
    "entries": [
      {
        "request": {
          "method": "GET",
          "url": "https://erp.internal.prod/api/v1/orders?status=paid&limit=20",
          "headers": [
            { "name": "Authorization", "value": "Bearer super_secret_token_123" },
            { "name": "Cookie", "value": "session=abc999" },
            { "name": "X-Api-Key", "value": "sk-live-9999" }
          ],
          "queryString": [
            { "name": "status", "value": "paid" },
            { "name": "limit", "value": "20" }
          ]
        },
        "response": {
          "status": 200,
          "content": {
            "mimeType": "application/json",
            "text": "[{\"id\":\"o1\",\"amount\":99.5,\"paid\":true}]"
          }
        }
      },
      {
        "request": {
          "method": "POST",
          "url": "https://erp.internal.prod/api/v1/orders",
          "headers": [
            { "name": "Authorization", "value": "Bearer super_secret_token_123" },
            { "name": "Content-Type", "value": "application/json" }
          ],
          "postData": {
            "mimeType": "application/json",
            "text": "{\"sku\":\"A-1\",\"qty\":2}"
          }
        },
        "response": {
          "status": 201,
          "content": {
            "mimeType": "application/json",
            "text": "{\"id\":\"o2\",\"ok\":true}"
          }
        }
      }
    ]
  }
}`
	out, err := TranspileToAPI("har", har, "erp")
	if err != nil {
		t.Fatalf("TranspileToAPI HAR failed: %v", err)
	}
	assertValidGeneratedAPI(t, out, 2)
	for _, forbidden := range []string{"super_secret_token_123", "abc999", "sk-live-9999", "Authorization", "Cookie", "https://", "erp.internal.prod"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("HAR transpiler leaked forbidden token %q:\n%s", forbidden, out)
		}
	}
}

func TestTranspileToAPI_Curl_MultiCommandAndStripsAuth(t *testing.T) {
	curlCmds := `
curl -X POST "https://api.mall.com/v1/orders/create" \
  -H "Authorization: Bearer secret_xyz" \
  -H "Cookie: sid=topsecret" \
  -H "Content-Type: application/json" \
  -u "admin:pass123" \
  -b "session=badcookie" \
  -d '{"sku": "SKU-1", "qty": 3, "express": true}'

curl -G "https://api.mall.com/v1/orders?status=open&page=1" \
  -H "X-Auth-Token: leak_token_777"
`
	out, err := TranspileToAPI("curl", curlCmds, "mall")
	if err != nil {
		t.Fatalf("TranspileToAPI curl failed: %v", err)
	}
	af := assertValidGeneratedAPI(t, out, 2)
	for _, forbidden := range []string{"secret_xyz", "topsecret", "pass123", "badcookie", "leak_token_777", "Authorization", "Cookie", "https://", "api.mall.com"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("curl transpiler leaked forbidden secret/host %q:\n%s", forbidden, out)
		}
	}
	if af.Endpoints[0].Method != "POST" || af.Endpoints[0].Effect != "write" {
		t.Fatalf("expected first curl endpoint POST/write, got %+v", af.Endpoints[0])
	}
	if af.Endpoints[1].Method != "GET" || af.Endpoints[1].Effect != "read" {
		t.Fatalf("expected second curl endpoint GET/read, got %+v", af.Endpoints[1])
	}
}

func TestTranspileToAPI_RejectsInvalidInputs(t *testing.T) {
	if _, err := TranspileToAPI("graphql", "{}", "m"); err == nil {
		t.Fatal("expected error for unsupported format")
	}
	if _, err := TranspileToAPI("har", `{"log":{"entries":[]}}`, "m"); err == nil {
		t.Fatal("expected error for empty HAR entries")
	}
	if _, err := TranspileToAPI("curl", "curl -H 'Accept: application/json'", "m"); err == nil {
		t.Fatal("expected error for curl without URL")
	}
}
