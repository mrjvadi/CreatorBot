# Payment pages harness

The shared payment pages (`src/payments`) in a panel frame against `mock.ts`, a
stand-in for `payhttp.Admin` with made-up data.

    cd products/vpn/web && npx vite --config ../../webkit/dev/payments/vite.config.ts
    # http://localhost:5972/?theme=dark&lang=fa#/payments

Query: `theme`, `lang`, `perms=view|none`, `scenario=empty|error|slow`.
`node dev/payments/shoot.mjs <outDir> [only]` (from products/webkit, with the
server running) takes phone and desktop screenshots in both themes with the
installed Chrome.
