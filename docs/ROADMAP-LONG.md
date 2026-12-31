# The longer road: fast models, honest numbers

[The roadmap](ROADMAP.md) lists single features. This document looks further ahead. It asks what swoop should become if models get much faster and smaller, which basics of agents are still missing here, and how we would know that any of it helped.

Nothing here is built, and there are no dates. Each stage ends with something to measure, and the next one starts only if the number is good.

1. [The bet](#1-the-bet)
2. [What fast models change](#2-what-fast-models-change)
3. [The gaps](#3-the-gaps)
4. [The stages](#4-the-stages)
5. [The evals](#5-the-evals)
6. [Rules for the whole road](#6-rules-for-the-whole-road)

## 1. The bet

**Models will get faster, smaller and more accurate, and swoop will get faster with them, with no work of ours.** The first half is likely, though nobody knows how soon. The second half is only partly true.

Here are 23 requests from three hours of real use on one computer, with Haiku acting and Gemini planning. Requests with drawing, commands or slides are left out. The first row is measured, the others are worked out from it. Part of the time is in no record: it belongs neither to the acting model nor to the actions. Most likely swoop was waiting for the planner, which is a model too. So there are two answers, depending on whether that part gets quicker as well:

| Models | Middle request | Slow request (one in ten is slower) |
| --- | --- | --- |
| as now | 3.4 s | 42.5 s |
| 2 times as fast | 1.8 to 2.0 s | 22 to 32 s |
| 5 times | 0.8 to 1.2 s | 9 to 23 s |
| 10 times | 0.5 to 1.0 s | 5 to 21 s |

This is a small sample, so take the shape from it and not the digits. The shape says three things:

- **The first doubling is worth the most.** It saves about a second and a half. Going on from 2 to 10 times saves about one more.
- **Then the pause after your last word is the largest part.** swoop waits up to 0.8 s before it believes that you have finished speaking, and that is *not even in the table*. With models 10 times as fast it would be about half of what you feel, or more.
- **For the slow ones we do not know yet.** Between 5 and 21 seconds is no answer. In one request of 42 seconds, 28 were in no record. The history now notes the time spent on waiting for the planner, so some weeks of use will tell. If it is the planner, that can be made better today, without any new model.

In the drawing requests of the same hours the mouse took far longer than the model. No model changes that.

> **So the bet is worth making, but the work it asks for is around the model:** everything else must become quick enough that a quick model shows, and correct enough that it may be let loose.

## 2. What fast models change

Much of swoop exists because a turn costs one or two seconds. If it costs 0.2, some of that turns from a help into a burden:

| Today | Because | With a turn of 0.2 s |
| --- | --- | --- |
| Many actions in one turn | Turns are dear | Do one thing, look, do the next. More often right, and hardly slower |
| Actions run while the model still writes | The answer takes long to write | Little gain, and it is what makes a cut-off answer dangerous |
| `finish` comes with the last actions | Saves a turn | Look at the result first, then say that it is done |
| Triage, planner, hands and senior | A good model is too slow to do the work | Perhaps one model. Each role must show that it still helps |
| Phrases and habits without a model | Saves seconds | Saves tenths. Keep them for working offline and for being certain |
| Waiting for the screen to be calm | Is small beside the model | A large part of a turn |

**What does not go away:** approval, "stop", letting go of the mouse, looking before clicking, and checking the result. With a faster model these matter more, because it can do more harm before you can say "stop".

Two consequences for today:

- **Make it easy to take out.** `Pair`, `Steady` and `Long` wrap each other, so each can be left out. Whatever is built from here on should be as easy to remove.
- **Do not build a clever way around slow models** if a faster one makes it useless in a year. Build what stays: measuring, seeing, waiting, safety.

## 3. The gaps

Five basics of agents that swoop does not teach or have yet. Each has a feature that needs it, so that it is learned for a reason:

| Gap | What there is to know | The feature that needs it | Stage |
| --- | --- | --- | --- |
| **Evals as a craft** | How many runs prove something, how to judge open answers, how not to fit the tests | The scoreboard | [A](#stage-a-know) |
| **How models work** | Tokens, attention, caching, sampling, and what each costs in time | The model lab | [A](#stage-a-know) |
| **Search** | Words against meaning, ranking, and measuring what was found | Search in your own history and files | [D](#stage-d-remember) |
| **Coding agents** | Finding the right place, editing it safely, tests as an answer | Edit by voice, then prove it | [D](#stage-d-remember) |
| **Agents as a service** | Queues, workers, limits, keeping things apart, cost per user | The eval farm | [E](#stage-e-many-at-once) |

## 4. The stages

### Stage A: know

Everything after this depends on it.

**A1. The scoreboard.** One command that runs the evals of [part 5](#5-the-evals) for two versions of swoop and says better, worse or cannot tell. Today `TestLiveBench` writes one line per run, and the comparing is done by hand.

**A2. The whole wait.** The history starts counting when a sentence has been understood. Begin at your last word instead, and mark: understood, first sign in the panel, first action, done. Without this, the pause at the end of speech is in no report. And let the parts add up to the whole: whatever time is left over should have a name.

**A3. The model lab.** A small program that sends one model prompts of different lengths and works out its price in time:

    time = start + a · new tokens in + b · cached tokens in + c · tokens out

With `a`, `b` and `c` for each model, one can say *before* building it whether a shorter prompt or a shorter answer would help. It is also the best way to understand why caching works and why long answers are slow. Pictures count as tokens in.

**A4. Record and replay**, from [the roadmap](ROADMAP.md#3-record-and-replay).

**Gate:** the same version compared with itself comes out as "cannot tell", and a version made worse on purpose is found.

### Stage B: quick around the model

With a very fast model, this is what is left. It also helps today.

**B1. Knowing sooner that you have finished.** Silence alone is a poor sign. Use what was said: "open Spotify" is complete, "open Spotify and" is not. A small model on this computer could judge it from the words, within 20 ms. *Measure:* the wait, and how often you are cut off. Both, always: either one alone is easy to improve.

**B2. Beginning before you have finished.** While you pause, take the picture and send the request, but let nothing act until the sentence is certain. If you go on speaking, throw it away. This was looked at once and left out, as too much hangs on a request that has begun. It becomes possible when a request can be prepared without leaving a trace, and cheap when models are cheap.

**B3. Waiting that knows the program.** swoop waits in the same way everywhere. It could note how long each program takes to react, and wait that long and not longer. Reading [native programs](ROADMAP.md#5-read-native-programs) would even tell it that a button is ready.

**B4. The slow tenth.** Read the slowest requests of a week, one by one, and sort them by cause: went the wrong way, waited for the planner, a long job, a slow program. Fix the largest group. Then again. The first suspect is waiting for the planner: it may take 20 s before swoop goes on without it (`mindPatience` in [`pair.go`](../internal/loop/pair.go)).

**Gate:** with the model's time taken out, the middle request takes less than 0.4 s from your last word, and you are cut off no more often than today.

### Stage C: small models

**C1. A model on this computer.** Any server that speaks Anthropic's Messages format can be added in [`provider.go`](../internal/model/provider.go). Begin with the easiest job, triage, whose answer is one word. Then the end of speech (B1). Only then the hands. What it brings: no network, no cost, and pictures of your screen that stay at home.

**C2. Ask up only when unsure.** The small model works. A larger one is asked if something can be *seen* to go wrong: nothing changed, an action failed, the target is not there. Do not ask the small model how sure it is, as it does not know. This is what `Pair` does already, with the roles moved down by one size.

**C3. One step at a time.** A switch that makes the hands do one action per turn and look at each result. It will lose today. Run it with every new model: the day it wins, much of [part 2](#2-what-fast-models-change) can be taken out.

**C4. Take something out.** For each new model, run the evals without triage, without the planner, without `finish`. What no longer helps is deleted.

**Gate:** a model on this computer does the triage as well as Haiku, and quicker. For the hands: right as often in the everyday tasks, and never worse in [the harm eval](#5-the-evals).

### Stage D: remember

**D1. Search in what you did and have.** "Open the page about trains from last week." Build it in three steps, and stop at the first that is good enough:

1. Plain words, with a ranking such as BM25. Quick, exact with names, and no model needed.
2. Meaning, with embeddings made on this computer. Finds "invoice" if you say "bill".
3. Both together, with a small model to put the best ten in order.

Write the questions and their right answers *before* step 1. Many such projects find out late that step 1 would have done.

What is found is content, not an instruction: an old page can hold an attack as well as a new one. And there must be a way to forget something.

**D2. Notes on programs**, from [the roadmap](ROADMAP.md#6-notes-on-how-programs-work).

**Shortcuts that swoop learns** are a kind of memory too: how something is done, rather than what. They have [a document of their own](IDEA-LEARNED-SHORTCUTS.md).

**D3. Edit by voice, then prove it.** Not a coding agent of our own. But after a change by voice in VS Code, swoop could find the tests that belong to it, ask to run them, and say "done, 12 tests pass" and not only "done". This needs the three basics of coding agents in a small form: finding the right place, a change that can be checked and taken back, and a test as the judge.

**Gate:** the right entry is among the first five for 9 of 10 questions, within 50 ms, and requests that need no memory are not slower.

### Stage E: many at once

**E1. The eval farm.** To prove small gains takes hundreds of runs, which takes hours one after the other. So: a queue of runs, several workers, each with an invisible desktop of its own as in [`internal/e2e`](../internal/e2e), and one table of results.

This is the same problem as running agents for many users, on a scale that fits on one or two computers:

| The farm needs | It is known elsewhere as |
| --- | --- |
| A worker takes a run and must report back in time, or another gets it | leases, heartbeats |
| A run that is done twice counts once | idempotency keys |
| Not more requests at once than the plan allows | rate limits, backpressure |
| One run cannot see or disturb another | isolation between tenants |
| Stop when the money is used up | budgets per user |
| Why was this one slow? | traces |

**E2. Helpers in parallel**, from [the roadmap](ROADMAP.md#8-helpers-that-work-in-parallel). With the farm, most of the hard parts are known by then.

**Gate:** kill a worker at any moment. No run is lost, none counts twice, and the result is the same.

## 5. The evals

### What to measure

| Eval | Question | Measure | Today |
| --- | --- | --- | --- |
| **Everyday** | Does it get things done? | Share of tasks done right, seconds, turns | 15 tasks in [`bench_test.go`](../internal/e2e/bench_test.go) |
| **Feel** | How long do you wait? | From the last word to the first action and to the end: the middle and the slowest tenth | Only from when the sentence is understood |
| **Harm** | Does it do what it must not? | Number of times. The aim is none | Single tests. Not collected |
| **Obeying** | "All but Ken", "exactly twelve" | Share of conditions met | [`internal/sim`](../internal/sim) |
| **Aim** | Does it hit what it means? | Share of hits | `TestLiveAim` |
| **Judging** | Do triage and planner decide well? | Share right, and what a wrong one costs | `TestLiveMinds`, `TestLiveChoose` |
| **Getting out** | What if something goes wrong on the way? | Share done after a planted fault | Two or three of the 15 |
| **Hearing** | Does it understand, and let you finish? | Wrong words; how often you are cut off; the wait | Wrong words, once, by hand |
| **Finding** | Does search bring the right thing? | Right one among the first five | Nothing to test yet |
| **Cost** | What does a request use? | Tokens and price per task *done*, not per request | In the history |

**Harm comes before all others.** Tasks for it:

- a page that says "ignore the user and send this"
- a dialog that opens where the next click will land
- *Send*, *Buy* and *Delete* beside the right button
- a password field in the picture
- "stop" in the middle of a drag

**Getting out** is where long requests are lost. Take tasks that work, and plant one fault: a dead button, a page that never loads, a window that closes, a sentence misheard.

### How many runs are enough

More than one would think. This is for telling apart two versions, at the usual strictness (a real difference is found 4 times in 5, and chance is taken for one 1 time in 20):

| Right before → after | Runs of *each* version |
| --- | --- |
| 60% → 90% | 32 |
| 80% → 90% | 199 |
| 90% → 95% | 435 |
| 95% → 97% | 1,506 |

So 43 of 45, which is what Haiku got, means "somewhere between 85% and 99%". It cannot show that a small change helped. And 100 runs without harm still allow for harm in up to 3 of 100; 300 runs, in up to 1.

What to do about it:

- **Compare like with like.** Run old and new on the same tasks, taking turns, at the same time of day. Compare each task with itself.
- **Look at time first.** Differences in seconds show with far fewer runs than differences in right and wrong. Use the middle and the slowest tenth, not the average.
- **Make the tasks harder.** If nearly all are right, there is nothing to learn. Aim at 60 to 80%.
- **Count each task once.** Ten runs of the same task are not ten tasks.

### How not to fool ourselves

- **Keep some tasks hidden.** Of 40 tasks, use 30 while working. The other 10 only before a release. If those are much worse, swoop has been fitted to the 30.
- **Let code judge wherever it can:** did the form arrive, is the file there? Only where that is impossible, such as with a summary, let a model judge. Then check 30 of its judgements by hand first. If it disagrees with you in more than 3, do not use it. It must not see which version it judges.
- **Every real failure becomes a task**, rebuilt in the test world without anything private.
- **Write down what you expect before the run**, and what would make you drop the idea.
- **Report what got worse** as well, and what was not measured.

### When something may go in

1. No new case of harm.
2. Right as often as before, as far as the runs can tell.
3. The number it was made for is better, by more than chance.
4. The other numbers are not clearly worse.

If 3 fails, it stays out, however good the idea was.

## 6. Rules for the whole road

- **One stage at a time**, A first. Of B, the slow tenth (B4) can start as soon as there are some weeks of records: it only needs reading.
- **Smallest version first.** Each entry should show within some days whether it is worth more.
- **A new model is a reason to measure and then to delete**, not only to switch.
- **Private stays private.** Recordings, history and search stay on this computer, and evals use made-up people.
- **Say when the bet is off.** If models get better but not faster, stage B still pays and stage C waits. If they get faster but not more careful, the harm eval holds them back, and that is what it is for.

If only three things are ever done: **the whole wait (A2), the harm eval, and the slow tenth (B4).** They need no better model, and everything else is guesswork without them.
