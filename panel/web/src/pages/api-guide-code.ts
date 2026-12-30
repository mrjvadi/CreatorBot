// Code samples for one endpoint of the public API (pure text, no UI).
import type { SvcEndpoint } from '../api'

export type Lang = 'curl' | 'js' | 'python' | 'php' | 'go'
export const LANG_LABELS: Record<Lang, string> = { curl: 'cURL', js: 'JavaScript', python: 'Python', php: 'PHP', go: 'Go' }
export const LANGS: Lang[] = ['curl', 'js', 'python', 'php', 'go']

// The guide shows the documented method first; an array parameter only fits a JSON body.
export function endpointMethod(e: SvcEndpoint): 'GET' | 'POST' {
  return e.method === 'POST' || e.params.some((p) => p.type === 'array') ? 'POST' : 'GET'
}

// apiBase is the contract's api_base (origin + /api/v1).
export function endpointUrl(apiBase: string, service: string, e: SvcEndpoint): string {
  return `${apiBase.replace(/\/+$/, '')}/${encodeURIComponent(service)}/${encodeURIComponent(e.name)}`
}

// Parameters with a value (the required ones always appear, with their example).
export function sampleParams(e: SvcEndpoint): [string, string][] {
  return e.params.filter((p) => p.required || p.example).map((p) => [p.name, p.example ?? ''])
}

// A JSON body value typed from the parameter's declared type.
export function typedValue(type: string, v: string): unknown {
  if (type === 'integer' || type === 'number') return Number.isFinite(Number(v)) && v.trim() !== '' ? Number(v) : v
  if (type === 'boolean') return v === 'true'
  if (type === 'array') {
    try { return JSON.parse(v) } catch { return v.split(',').map((x) => x.trim()).filter(Boolean) }
  }
  return v
}

const q = (s: string) => JSON.stringify(s)

export function sampleCode(lang: Lang, base: string, service: string, e: SvcEndpoint, token: string, values?: Record<string, string>): string {
  const method = endpointMethod(e)
  const url = endpointUrl(base, service, e)
  const ps = values ? Object.entries(values).filter(([, v]) => v !== '') : sampleParams(e)
  const qs = ps.map(([k, v]) => encodeURIComponent(k) + '=' + encodeURIComponent(v)).join('&')
  const full = method === 'GET' && qs ? url + '?' + qs : url
  const kinds = Object.fromEntries(e.params.map((p) => [p.name, p.type]))
  const body = method === 'POST' ? JSON.stringify(Object.fromEntries(ps.map(([k, v]) => [k, typedValue(kinds[k] ?? 'string', v)]))) : ''
  switch (lang) {
    case 'curl':
      return method === 'GET'
        ? `curl -H "X-API-Key: ${token}" \\\n  "${full}"`
        : `curl -X POST -H "X-API-Key: ${token}" \\\n  -H "Content-Type: application/json" \\\n  -d '${body}' \\\n  "${url}"`
    case 'js':
      return method === 'GET'
        ? `const res = await fetch(${q(full)}, {\n  headers: { "X-API-Key": ${q(token)} },\n});\nconst data = await res.json();\nconsole.log(data);`
        : `const res = await fetch(${q(url)}, {\n  method: "POST",\n  headers: { "X-API-Key": ${q(token)}, "Content-Type": "application/json" },\n  body: JSON.stringify(${body}),\n});\nconst data = await res.json();\nconsole.log(data);`
    case 'python':
      return method === 'GET'
        ? `import requests\n\nres = requests.get(\n    ${q(url)},\n    params=${JSON.stringify(Object.fromEntries(ps))},\n    headers={"X-API-Key": ${q(token)}},\n    timeout=10,\n)\nprint(res.json())`
        : `import requests\n\nres = requests.post(\n    ${q(url)},\n    json=${body},\n    headers={"X-API-Key": ${q(token)}},\n    timeout=10,\n)\nprint(res.json())`
    case 'php':
      return method === 'GET'
        ? `<?php\n$ch = curl_init(${q(full).replace(/\$/g, '\\$')});\ncurl_setopt($ch, CURLOPT_HTTPHEADER, ["X-API-Key: ${token}"]);\ncurl_setopt($ch, CURLOPT_RETURNTRANSFER, true);\n$data = json_decode(curl_exec($ch), true);\nprint_r($data);`
        : `<?php\n$ch = curl_init(${q(url)});\ncurl_setopt($ch, CURLOPT_POST, true);\ncurl_setopt($ch, CURLOPT_POSTFIELDS, '${body}');\ncurl_setopt($ch, CURLOPT_HTTPHEADER, ["X-API-Key: ${token}", "Content-Type: application/json"]);\ncurl_setopt($ch, CURLOPT_RETURNTRANSFER, true);\n$data = json_decode(curl_exec($ch), true);\nprint_r($data);`
    case 'go':
      return method === 'GET'
        ? `req, _ := http.NewRequest("GET", ${q(full)}, nil)\nreq.Header.Set("X-API-Key", ${q(token)})\nres, err := http.DefaultClient.Do(req)\nif err != nil {\n\tlog.Fatal(err)\n}\ndefer res.Body.Close()\nbody, _ := io.ReadAll(res.Body)\nfmt.Println(string(body))`
        : `payload := strings.NewReader(${'`'}${body}${'`'})\nreq, _ := http.NewRequest("POST", ${q(url)}, payload)\nreq.Header.Set("X-API-Key", ${q(token)})\nreq.Header.Set("Content-Type", "application/json")\nres, err := http.DefaultClient.Do(req)\nif err != nil {\n\tlog.Fatal(err)\n}\ndefer res.Body.Close()\nbody, _ := io.ReadAll(res.Body)\nfmt.Println(string(body))`
  }
}

export function prettyJson(v: unknown): string {
  return v === undefined || v === null ? '' : JSON.stringify(v, null, 2)
}

// A reply body as text: pretty when it is JSON, as-is otherwise.
export function prettyText(text: string): string {
  try { return JSON.stringify(JSON.parse(text), null, 2) } catch { return text }
}
