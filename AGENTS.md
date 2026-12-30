# For agents working on IsoTTY

## The agreed models

Two models in `docs/model/` say what the human and the agents agreed IsoTTY is. Read them before you design a change.

* `usecase.svg`: who can do what with IsoTTY.
* `data.html`, to open in a browser: every piece of data IsoTTY keeps and reads back, with where it is kept, its fields, and how the pieces relate.

What follows from these models may be done. What does not follow from them is not put into `main`, a release or the documents until the human has agreed to the change of the model it needs: say what the model lacks, and propose that change. Trying something out, a prototype or an investigation, is not held back by this.

## Keeping them true

* A change that adds, removes or changes data IsoTTY keeps changes `data.html` in the same change. The model is the JSON in the page's `data` script element and is edited there; nothing generates it. Open the page to see that it still shows.
* `data.html` holds what is kept and read back, and nothing else: no behaviour, no path of a request, nothing held only in memory, however useful it seems to say there.
* The use case diagram says who can do what, and nothing else: a feature, a command or a kind of resource gets no ellipse of its own. The SVG file is the diagram and is edited by hand; nothing generates it.
* Where you find the code and a model apart, tell the human; do not quietly bend one to the other.

## Drawing a refactoring

A refactoring's pull request carries a drawing, for the human to judge one thing by: what was written in many places and is now written once, and what stays with each place. Draw that and nothing else.

* A box is a file or a directory, under its real path. A part of a file, a package and what is made at run time are not boxes.
* Before is on the left and after on the right, and what is in both is the same box in both, so that what differs is what the eye finds.
* How many is shown by boxes, not written in one: two of the places as boxes of their own, and the rest as a line of text, "and 12 more like these".
* Every item in a box has a mark. What is the same in every place has a number, the same number wherever it is. What differs from place to place has a letter, another letter in each place: one letter for all of them would say they are the same.
* What a mark means is written where reading starts, in the boxes on the left. On the right the marks stand alone, and where they stand says what moved.
* An arrow says what it is, `uses`. No arrow tells of time, "becomes" or "taken out into": the same mark in another box says it.
* The names of functions, the languages and the steps of a build are left out, however true. What behaves differently after the change is not in the drawing either: it is listed in the pull request's text.

Write it as Mermaid in the pull request's description, where GitHub draws it and nothing is added to the repository.

```mermaid
flowchart TB
    subgraph h["On the host: a setting and its pin"]
        direction LR
        subgraph b["before"]
            direction TB
            b0["<b>host/gmail/</b><br/><b>(A)</b> what a Gmail setting holds<br/><b>(1)</b> read the setting<br/><b>(2)</b> compare it with the pin"]
            b1["<b>host/dir/</b><br/><b>(B)</b> what a directory setting holds<br/><b>(1)</b> read the setting<br/><b>(2)</b> compare it with the pin"]
            bm["and 12 more, each with a letter of its own and (1) (2) again"]:::more
            b0 ~~~ b1 ~~~ bm
        end
        subgraph a["after"]
            direction LR
            a0["<b>host/gmail/</b><br/><b>(A)</b>"]
            a1["<b>host/dir/</b><br/><b>(B)</b>"]
            am["and 12 more, each with a letter of its own"]:::more
            s["<b>host/pin/</b><br/><b>(1) (2)</b>"]
            am -- uses --> s
            a1 -- uses --> s
            a0 -- uses --> s
        end
        b ~~~ a
    end
    classDef more fill:none,stroke:none
```
