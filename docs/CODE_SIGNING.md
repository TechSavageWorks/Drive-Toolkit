# Code signing (Azure Artifact Signing)

`drive-toolkit.yml` signs `Drive-Toolkit.exe` and, before the build, the three scripts it runs: `src/app/Move-WindowsDrive.ps1`, `src/app/New-RescueDrive.ps1` and `shared/src/app/Expand-WindowsDrive.ps1` (in the checkout only). It uses the same account as the other TechSavageWorks programs:

- Endpoint `https://eus.codesigning.azure.net`, account `networktoolkit-signing`, certificate profile `jpaull-codesign`
- Microsoft's `sign` .NET tool, pinned in `SIGN_TOOL_VERSION`; timestamp `http://timestamp.acs.microsoft.com`, SHA-256

The job `signed` runs in the GitHub environment `release` and signs in over OIDC. There is no client secret, certificate file or password, and none may be added. It needs `AZURE_CLIENT_ID`, `AZURE_TENANT_ID` and `AZURE_SUBSCRIPTION_ID` as secrets, and a federated credential of the signing app that covers this repository's `release` environment.

- A release fails without valid, timestamped signatures; it is never published unsigned.
- Never sign a published file again: that changes its bytes and its published SHA-256.
- Each signed file counts toward the account's monthly signatures. Pull requests never sign.

## Never sign the same file twice

The owner's rule (2026-12-30): a file that is already signed and has not changed is never signed again. Every signature counts toward the account's monthly allowance, which all his apps share.

`scripts/Restore-SignedScripts.ps1` reads the signed scripts back out of the latest published program, which carries them byte for byte, and puts them in place before the build. Only scripts that changed since that release are signed. A copy counts only when it is the exact script plus a `Valid`, timestamped signature from the expected signer.

When a script has **not** changed since the release but no signed copy can be used, the build stops before it signs anything. Find out why (line endings, the program's name, the signer); don't work around it. To sign all of them again on purpose, put `[sign all again]` in the message of the commit that is pushed.

The program that was signed on the branch is published from `main` as it is, and the update test uses the published version before it (rule 1023).

CI runs `scripts/Test-SignedScriptReuse.ps1` against the published release. It uses no signature.
