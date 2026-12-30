# CreatorBot platform source

The current services live alongside the earlier management stack. The [product bot repository](https://github.com/mrjvadi/CreatorBot-products) contains the eight product and supporting services. Shared dependencies are included in both repositories so local module replacements resolve without symlinks.

| Area | Source |
|---|---|
| Bot creation and runtime | [creator](creator), [agentmanager](agentmanager) |
| Billing and advertising | [wallet](wallet), [ads](ads) |
| AI and operator interface | [aigate](aigate), [nilagent](nilagent), [panel](panel), [Muse](NIL-MUSE.md) |
| Group monitoring and Telegram | [groupwatch](groupwatch), [tgagent](tgagent), [emojisearch](emojisearch) |
| Routing and observability | [edge](edge), [monitor](monitor), [platform-nats](platform-nats) |
| Shared modules | [contracts](platform-contracts), [SDK](platform-sdk-go), [kit](products/kit), [webkit](products/webkit) |
| Local integration tools | [devstack](devstack) |

For the newer modules, enter the module directory and use GOWORK=off with Go commands. The root workspace describes the earlier stack. Build any embedded web projects first using npm ci and npm run build in their web directory. Configure deployment-specific values locally. Production releases, private infrastructure, authentication material, sessions and backups are intentionally excluded.
