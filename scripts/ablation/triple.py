"""A trials file, asked N times over.

    python3 scripts/ablation/triple.py trials/testsite.json data/ablation/x3.json [3]

One run of a condition is an anecdote: the model picks a different worker
kind for the same question on two runs of the same build, and that variance is
larger than most of what an ablation is trying to measure. So each condition is
asked N times, and the copies are named `<name>-r1`, `-r2`, `-r3` — which is
the suffix `errata-agent metrics --compare` groups back off, so three runs of a
fixture are one row with three runs under it.
"""

import json
import sys


def repeated(trials, times):
    out = []
    for run in range(1, times + 1):
        for trial in trials:
            copy = json.loads(json.dumps(trial))
            copy["name"] = f"{trial['name']}-r{run}"
            out.append(copy)
    return out


def main(argv):
    if len(argv) < 3:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    source, target = argv[1], argv[2]
    times = int(argv[3]) if len(argv) > 3 else 3
    with open(source) as file:
        trials = json.load(file)
    out = repeated(trials, times)
    with open(target, "w") as file:
        json.dump(out, file, indent=1)
    print(f"{len(out)} conditions ({len(trials)} × {times}) → {target}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
