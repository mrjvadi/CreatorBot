# Nil Agent and Muse

This branch is a source snapshot of the Nil Agent service and the panel hosting Muse. See [the agent guide](nilagent/README.md), [Muse access and policy management](nilagent/MUSE.md) and [the panel guide](panel/README.md).

The original workspace also supplies platform-contracts, platform-sdk-go, products/kit and products/webkit beside these modules. Those shared repositories are not part of this snapshot. Restore them before building. Use GOWORK=off in each module to use its local replacements. Build panel/web before compiling the panel server so its embedded dist exists.

No live configuration, credentials, chat database or generated builds are included. The deployment and documentation examples require site-specific configuration.
