# Offline public rule preparation

Use a trusted, isolated Linux maintenance host and Python 3.11 or later. The
inputs are two **complete, previously verified, locally retained** locks
from the same store described in [the inventory guide](README.md). Obtain
permission to use all material privately. Keep the store, selections,
projections and receipts outside Git and CI. Nothing here downloads, installs,
authorizes or activates a generation.

Use absolute paths to private, operator-owned storage, apart from any live
configuration directory. The two lock IDs identify source records. They differ
from HND2 receipts. Obtain the approved converter and its digest independently
of the source store. Supply the locally verified, normalized GeoSite category
and its independent digest. Both sides use the same converter and category.
If either retained projection cannot be reproduced, stop.

Run from the repository root, setting the variables privately. This example
uses Bash. When additional sources are needed, append `--current-services FILE`
and/or `--candidate-services FILE` to the array. Each private file contains
at most 96 ASCII bytes of whitespace-separated supported IDs.

```bash
umask 077
inputs=("$STORE" "$CURRENT_LOCK" "$CANDIDATE_LOCK"
        --tool "$TOOL" --tool-sha256 "$TRUSTED_TOOL_SHA256"
        --geosite "$GEO" --geosite-sha256 "$VERIFIED_GEO_SHA256")
python3 -B -m scripts.public_rules.prepare inspect "${inputs[@]}"
```

Inspect prints just two HND2 receipts to private stdout, current first. Review
the original comparison, source ownership and scope. Confirm the current
receipt against the registered generation and the candidate receipt against
the independently reviewed projection. For first enrollment use the same
approved lock and services twice. The device still needs its ordinary
registered generation and explicit initial confirmation.

Use a separately retained two-line file of expected receipts, each 64 lowercase
hex digits followed by LF. Never automatically pass inspection output into
pack. Digests alone cannot attest who approved the source.

```bash
python3 -B -m scripts.public_rules.prepare pack "${inputs[@]}" \
  --expected "$RETAINED_RECEIPTS" --out "$NEW_PRIVATE_DIR"
```

An existing destination is refused, even if empty. Use only a successful
`$NEW_PRIVATE_DIR/ready` containing `public-current.rules`,
`public-candidate.rules`, `public-review.lock` and `candidate.hnr1`.
A failed run may leave an unfinished directory. Discard the output of that
run and choose a fresh path. No device files are updated. This prepares
only the candidate MRS stream. The normal trusted local import, full review
of routing and DNS, permission decisions and explicit switch remain separate.
Floating sources remain observations and IP coverage is excluded.

Exit 0 means preparation completed. Exit 2 means a prerequisite or integrity
check stopped the command, or the arguments were invalid. Exit 1 means an
input or output failure. Neither command evaluates personal rules.
Run the offline regression with
`python3 -B -m unittest discover -s tests -p test_public_prepare.py -v`.
