# Activity grouping: action and place

## Intent

An app's activity details show near-duplicate rows that differ only in wording, such as "Browsing: Redscarepod", "Discussing executive dysfunction: Redscarepod" and "Searching Redscarepod". Labels can also claim things the user did not do (the user does not post on Reddit). One activity should appear as one row: "Browsing: Reddit r/redscarepod".

## Goals

- The same kind of activity in the same place always gets the same label, so its seconds add up in one row.
- Labels describe the kind of activity and where it happens, never the topic of a post, video or page.

## Non-goals

- Changing days that are already saved. Old labels stay as they are. The user chose this.
- Vector or embedding similarity (see Approaches).
- Changing the dashboard. It already shows whatever labels are saved.

## Anti-goals

- Private details in a place: people's names, email subjects, chat names, personal document names. These get no place, so the label is just the action, such as "Email".
- Merging different places because they are worded alike ("Browsing: Reddit" and "Browsing: YouTube" stay separate).

## Constraints

- Window titles stay in memory only. Only labels are saved, as before.
- The model is the existing local Qwen3 4B, run through llama.cpp. No new download.

## Approaches

1. **Action plus place (chosen).** The model picks an action from a fixed list and names the place. The app builds the label from both, so identical pairs merge exactly. This is cheap, predictable and needs no new model.
2. **Vector similarity on labels.** Rejected. Similar wording does not mean the same activity, so it would merge different places and miss same-place labels worded differently. It would also need a separate embedding model download.
3. **A stronger prompt only.** Rejected. A small model treats "reuse existing labels" as a suggestion, which is how the duplicates appeared.

## Design

- **Model output.** The JSON schema changes to `{"activities":[{"action": <enum>, "place": <string>}]}`, one entry per title, in order. The `action` enum is: Browsing, Reading, Watching, Listening, Coding, Writing, Editing, Gaming, Messaging, Email, Meeting, Shopping, Other.
- **Prompt.** The place is the website, project, game or community. For Reddit, it is the site and subreddit ("Reddit r/redscarepod"). For other sites, it is the site name. It is never a post, thread, video or page topic. Private activity gets an empty place. Reading a discussion is Browsing or Reading, not posting.
- **Existing places.** The prompt is given the app's existing places, not its full labels, and is told to reuse their exact spelling.
- **Building the label.** The label is `Action: Place`, or just `Action` when the place is empty. The place is cleaned (spaces collapsed, surrounding quotes and periods removed, length capped). If it matches one of the app's existing places when capital letters and spacing are ignored, the existing spelling is used.
- **Reading existing places.** These are taken from the app's saved labels for today that have the form `Action: Place` with an action from the list. Old free-form labels that do not have this form are ignored.
- **Unchanged.** Batching, retries, the label cache, the Unlabeled fallback and how labels are saved.

## Left to the builder

- The exact prompt wording, and caps on place and label length.
- Tests in `activities_test.go`, at least for building labels, matching existing places, and reading places from saved labels.
