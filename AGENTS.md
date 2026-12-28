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
