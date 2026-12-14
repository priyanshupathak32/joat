# 0003 - Defer Git interoperability; keep the design convertible

- **Status:** accepted (2026-12-14)
- **Context:** JoAT VCS uses SHA-256 object IDs and its own object format. Git defaults to SHA-1. Users may eventually want to move repositories between Git and JoAT in both directions. M001 (a four-week core) cannot carry that scope, and a converter is easiest to write once both formats are understood.
- **Options:**
  1. Use SHA-1 now so IDs match Git. Rejected: builds on an algorithm with a practical collision attack (SHAttered, 2017).
  2. Build import/export inside M001. Rejected: scope too large for the milestone, and the author does not yet know either format well.
  3. Defer, but keep the design convertible. **Chosen.**
- **Decision:** No Git interoperability in M001. Keep it as a planned future feature: `joat import <git-repo>` and `joat export`, in both directions, likely after the core VCS and Hub are stable.
- **Design rules that keep it cheap:**
  - Keep the object model Git-shaped (blob, tree, commit); only serialization and hash differ.
  - Isolate the hash algorithm behind one small piece of code so another algorithm, or two at once, can be supported later.
  - Do not let any code outside the object and storage packages assume the ID length.
- **Consequences:** A JoAT repo cannot be read by Git tools yet. A future conversion rewrites history: every ID changes, because commits embed parent and tree IDs. It needs an old-to-new ID mapping table, and it breaks anything that points at old IDs (signed commits, tags, issue links) unless the mapping is applied.
- **Revisit if:** the core VCS is stable and Hub work begins; users ask to migrate existing Git repos; Git's own SHA-256 transition becomes mainstream (that would make a SHA-256 to SHA-256 mapping simpler).
