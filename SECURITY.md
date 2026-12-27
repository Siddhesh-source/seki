# Security

**Please report a weakness privately,** through [GitHub's form](https://github.com/Siddhesh-source/seki/security/advisories/new), not as an issue.

Say what an attacker could do, and how to reproduce it. A way to exceed a limit beyond the bounds in [`docs/CONSISTENCY.md`](docs/CONSISTENCY.md), or to touch another namespace, counts as a weakness.

**Check a release before you use it:** `deploy/verify.sh 1.0.0` says whether the image, the chart and the programs come from the release workflow of this repository, and compares the list of what is inside (SBOM). There is no signing key that could be stolen: the workflow signs as itself. Only the newest release gets fixes.

**No independent person has reviewed the security of Seki yet.** There are only release candidates so far. Do not protect anything with them that matters. The [threat model](docs/THREAT_MODEL.md) lists what is considered, and what remains.
