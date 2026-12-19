# Get Out of the Model’s Way

*As models get stronger, the harness shrinks to its boundaries.*

Building good personal agent software at first seems like describing a shape-shifter to a sketch artist. The model that powers it is liable to change, vestiges of once-essential harness tooling need to be removed, and the user’s trust and expectations of their agent oscillate as one might expect from non-deterministic machines with access to credit card information. It’s an excellent space to explore because it forces you to think in primitives that survive constant evolution. I built Errata in mid-September after I downloaded Instinct and was impressed with the experience out of the box. Since then, Meta, xAI, and OpenAI have all released their own version of the personal agent, and OSS options like OpenClaw and Hermes continue to grow. Despite the size and scope of the firms competing in this space, they have all coalesced around a similar set of architectural decisions.

![Running total of personal agents released in 2026: 25 open-source repos and 4 company products](docs/write_up/releases.png)

The chief insight in building agent software is getting out of the model’s way. Many custom memory systems and RAG toolsets have fallen to a virtual machine with a shell enabled. The shell wins for two reasons: models are familiar with it from their training, and, more importantly, it is composable. The shell user has access to arbitrary transformations of input data with access to the intermediate products in their scratch workspace. This allows faster and cheaper iteration than a bespoke API. Imagine trying to express a point while forced to use a Mad Libs template rather than a blank sheet of paper.

![The same question asked through a bespoke API and through a shell](docs/write_up/api-vs-shell.png)

![A Mad Libs template with blanks too small for the answer](docs/write_up/madlibs.png)

Some of you are nervous now, because arbitrary transformation of input data is roughly equivalent to arbitrary code execution, and in many cases the restrictions are the point. This leads to our first standard decision: run agents in sandboxed compute environments. Define your security boundary at the ingress and egress of the box, and you can simplify certain threat models and cover a large subset of security concerns without having solved model interpretability.

![errata-agent: one process, its ingress and egress, and the sandboxes below it](docs/write_up/architecture.png)

Now we have a powerful agent, but it is still not *useful.* When you use a personal agent, you do not want the agentic coding experience of context management. The user of a personal agent should not know what compaction is, let alone have to remind their agent of facts and preferences. A user should never have to wait to speak to their agent; this is the agentic system equivalent of never blocking UI on the main thread. So we need a system that can quickly recall user preferences and ongoing tasks as well as a system that can deploy agents on other threads and reintegrate their output into the main thread. In the spirit of “get out of the model’s way,” you could let it search the transcript and build relevant context every time, but this doesn’t take advantage of the implicit hierarchy of data a transcript cannot see. Important facts are referenced often and lend themselves to generalizable insights. A human cannot recall every word of every conversation with another person, so we pick and choose what is important. An agent can remember, but context is precious, and scanning the full transcript every time is not worth the latency. For Errata, the memory system involves built-in search tooling over the conversation transcript as well as durable files detailing user preferences that are written and reviewed nightly.

![How the search tool ranks the record by word and by meaning](docs/write_up/search.png)

We want to avoid having the model over-index on a single instance or phrase while still learning about the user. “I’m feeling like otoro today” should not turn into recommendations for sushi restaurants every time a user asks for a nearby place to eat. Durable preferences like “I enjoy The Infatuation and Beli-reviewed places” should inform recommendations in the future. Both phrases will appear in a search over the transcript, so we need a place for curated insights about the user. These insights are recorded in daily and weekly rollups of the transcript written by a separate agent. If the main thread is instructed to be helpful and warm, the writer of preferences should be analytical, direct, and interested in meaningful inductions. The outputs of the writer are markdown files that represent either the summary of a day or distinct preference files once enough data on a certain subject is available.

![From transcript to memory files to the main agent](docs/write_up/memory.png)

When a user writes to the agent, the agent has the option to use a search tool that automatically shows the agent the top k relevant files given the embedded vector representation of the query. The agent can choose to read the files it deems relevant, search its files, and transcripts for more information or respond to the user. This begins to approach a bespoke tool, but it captures the data hierarchy we mentioned before and is a result of a coordination problem that appears when you start chaining agents in different sandboxes. The writer and the main thread agent never interact directly; their relationship is one where the writer’s output is the main thread agent’s input, and for inter-agent communication we need a contract. This is the second standard decision: while intrabox agents should lean toward greater freedom, interbox agents need structured contracts. In Errata’s case, this contract is represented at the CLI tool level, but you’ll see MCPs and APIs fill the same role.

Now the agent can know things about the user, and if you give it browser access, it can work on behalf of the user. Browser use is not the domain of the main agent because it is slow and blocks the user. Errata allows agents to spawn other agents with well-specified briefs tied to a particular task and objective. These agents have their own box and every tool the main agent has except for the ability to speak to the user. These agents are also the only ones with access to the browser-use tool; the main agent can conduct quick searches through web calls but never lock itself in a long browsing session. Having the main agent be the sole interlocutor with the user has the benefits of allowing a worker agent to ask questions and get responses from the main agent without bothering the user, as well as keeping highly sensitive tasks like payments and access approvals outside of the worker agent, the main prompt injection vector.

The main agent can peer into the worker agent’s context when it needs to, but the chief artifact is the worker’s summary at the end of its session. The main agent uses this to evaluate whether tasks are completed and update the to-do list. By keeping the task infrastructure in the remit of the main agent exclusively, we avoid synchronization and judgment issues. This leads us to another industry standard: one main agent coordinator over a number of sub-agents. So far, we have sandboxed agents with contracts for interbox communications, with one agent taking the lead on task management and user communication. How do we know it works?

![Trial results by lane: 252 of 262 checks passed](docs/write_up/trials.png)

Lurking behind every decision made in Errata are the benchmark results. Since these systems evolve rapidly, we need repeatable evaluations to determine whether a new tool or prompt change causes regressions. The errata-agent-oss repo comes with 9 lanes of tasks exercising everything from scheduling to browser use to preference adherence. This corpus of expected behavior becomes the primary specification you build against; everything else you must be willing to reconsider as models improve and absorb harness capabilities. As you grow your product, your ability to adapt will correlate with the decisions you made early on. You therefore keep your decisions simple and your systems modular, and you’ll find other people are doing the same. So what does the “standard architecture” look like?

![The standard architecture of a personal agent](docs/write_up/standard.png)

Every decision in an agentic system must answer the same questions:

1. How do I enable high-trust functionality in a low-trust environment?
2. How do I avoid handicapping increasingly powerful models?
3. How do I present a seamless agentic experience to the user?

We’re not just interested in the answers; we’re interested in how quickly improvements in models and increases in user familiarity change the answers themselves. It’s hard to describe the face of a shape-shifter, but you’ll be able to recognize its shadow if you know what to look for.
