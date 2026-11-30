# Verifying a model

A model is supported only once it was proven on the real machine. That
proof is passing evidence: a record below `evidence/<model>/` with the
status `runtime-verified` or `hardware-validated`, made on the model's
current closure. `oddc status` tells whether a model is `verified`,
`changed` or `unverified`; see [WORKFLOW.md](WORKFLOW.md#the-oddc-command).

## What each status proves

- `documented`: written from documentation; proves nothing.
- `detected`: the machine was seen; proves nothing.
- `runtime-verified`: the machine ran a deployment of the model. Its
  identity matched (`identity: pass`) and every driver the catalog names
  for a component was bound to it.
- `hardware-validated`: runtime-verified, and every part of the model was
  tested by hand and works as the catalog says.

The last two are written only when the record proves them, and the
validator rejects passing evidence on the current closure that does not.

## The results hardware-validated needs

One result per part of the resolved model, named by its path:

- `identity`
- every component, as `hardware.network.wifi.primary`: it works. A
  component whose entity sets `support.linux.status` to `unsupported` must
  be `unsupported`: it is present and cannot be used on Linux, for the
  reason the entity gives.
- every capability, as `capabilities.usb4`: it works. A capability the
  catalog sets to `false` must be `not-exposed`: the machine really lacks it.
- every quirk, as `quirks.fprintdResume`: the problem it works around does
  not occur with it. A quirk limited to a kernel range is applied only when
  the system's kernel is in that range; when it is not, the deployment
  lists it in `/etc/oddc/inactive-quirks.json`, the record copies it to
  `inactiveQuirks`, and its result must be `not-affected`: the kernel in
  use does not have the problem.
- every policy section, as `policy.thermal`: the system behaves as it says.
- every security finding the model references, by the reference's path,
  as `security.thunderboltDma`: `confirmed`, the finding holds on this
  machine (its `check` shows it). See [SECURITY.md](SECURITY.md).

`policy.secureBoot` is not on this list. It is the model's Secure Boot
enrollment result, and the one record it names proves it (see below).

Every one of them is `pass` unless named otherwise above. You do not have
to look them up: `oddc evidence record --status hardware-validated` lists
each one missing and writes nothing until none is.

## Steps

1. Take the model's verify branch into the workspace:
   `oddc workspace --branch verify/<vendor>/<model>`. Deploy the model on
   the machine from that branch, so `/etc/oddc` holds it. The steps below
   use the workspace; recording refuses when the deployed model is not the
   one in it. To record into another checkout, add `--root DIR` to the
   `evidence record`, `status` and `contribute` steps.
2. `oddc doctor` must pass.
3. Test each part, then record:

       oddc evidence record --status hardware-validated \
         --result hardware.network.wifi.primary=pass \
         --result capabilities.chargeThresholds=not-exposed \
         ...

   The record holds the OS, kernel, BIOS, the ODDC revision and closure of
   the deployment and the drivers bound to each component; nothing that
   identifies the machine or you.
4. The record prints the model's status in the catalog it went into; it
   must say `verified`. A plain `oddc status` reads the deployed catalog
   in `/etc/oddc`, which does not hold the new record; check it again with
   `oddc status --root ~/.local/share/oddc`.
5. Send it with `oddc contribute`; it targets the verify branch.
6. Once that is merged, open a pull request from the verify branch into
   `staging`. CI fails it unless every model it changes is `verified`.

If anything fails, record what was tested with `--status detected` and the
failing results, and fix the catalog before trying again. Any later change
to the model's closure makes it `changed`, and it must be proven again.
Text for people is not part of the closure: the `summary` of a policy
section or a quirk changes nothing on the machine. Neither is
`policy.secureBoot`, so recording it does not make other evidence stale.

## The Secure Boot enrollment result

`policy.secureBoot` in the model's own file is `{"status": "verified",
"evidence": ID}` or `{"status": "failed", "evidence": ID}`. A model without
it is untested. `ID` is a record of the same model with the result
`policy.secureBoot` set to `pass` (for `verified`) or `fail` (for
`failed`). A `verified` record must be `runtime-verified` or
`hardware-validated`. The record's `environment` names what the result
depends on: `bios`, `os`, `oddc` and `shimSigner`, the `sha256:` digest of
the CA certificate that signed the shim the machine booted. Validation
refuses anything else, an entry that comes through a reference, and any
overlay that sets, changes or removes it.

To record it, install with shim, enroll your key with `mokutil --import`,
reboot into the installed system, and run as yourself (no root needed):

    oddc evidence secureboot --mok-cert MOK.der \
      --shim-signer sha256:<digest of the CA that signed shim>

`--mok-cert` is the certificate you enrolled, DER or PEM. The command reads
`/sys/firmware/efi/efivars` and `/sys/kernel/security` (`--efivars`,
`--securityfs`) and checks four steps, each one a result in the record:

- `secureBoot.firmware`: `SecureBoot` is 1 and `SetupMode` is 0.
- `secureBoot.shim`: shim started and left `MokListRT` with its runtime
  attributes, and its own validation is on (`MokSBStateRT` absent or 0).
- `secureBoot.key`: `MokListRT` (and `MokListRT1`, ...) holds the key.
- `secureBoot.lockdown`: the kernel runs with lockdown `integrity` or
  `confidentiality`. Without the lockdown LSM
  (`CONFIG_SECURITY_LOCKDOWN_LSM`) or `lockdown=integrity`, this fails.

`policy.secureBoot` is `pass` only when all four pass. A failed step prints
why; the reason is not recorded. The record is `runtime-verified` by default
and takes the other `evidence record` flags. Then set the model's
`policy.secureBoot` entry to the record's ID: `verified` for a `pass`,
`failed` for a `fail`. When a variable cannot be read, or is a link, a FIFO
or larger than a UEFI variable can be, the command stops and records
nothing.
