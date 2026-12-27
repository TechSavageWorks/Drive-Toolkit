# Code signing (Azure Artifact Signing)

`drive-toolkit.yml` signs `Drive-Toolkit.exe` and, before the build, the three scripts it runs: `src/app/Move-WindowsDrive.ps1`, `src/app/New-RescueDrive.ps1` and `shared/src/app/Expand-WindowsDrive.ps1` (in the checkout only). It uses the same account as the other TechSavageWorks programs:

- Endpoint `https://eus.codesigning.azure.net`, account `networktoolkit-signing`, certificate profile `jpaull-codesign`
- Microsoft's `sign` .NET tool, pinned in `SIGN_TOOL_VERSION`; timestamp `http://timestamp.acs.microsoft.com`, SHA-256

The job `signed` runs in the GitHub environment `release` and signs in over OIDC. There is no client secret, certificate file or password, and none may be added. It needs `AZURE_CLIENT_ID`, `AZURE_TENANT_ID` and `AZURE_SUBSCRIPTION_ID` as secrets, and a federated credential of the signing app that covers this repository's `release` environment.

- A release fails without valid, timestamped signatures; it is never published unsigned.
- Never sign a published file again: that changes its bytes and its published SHA-256.
- Each signed file counts toward the account's monthly signatures. Pull requests never sign.
