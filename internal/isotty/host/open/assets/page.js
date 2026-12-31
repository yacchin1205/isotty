// The page isotty shows a file in: the annone viewer, with the comments
// and what the human wrote by hand kept by the server that served this
// page.
import { Viewer } from './annone.js';

const { name, kind, raw, reviews, handwriting, reviewTool, files, pdfjs } = document.body.dataset;
Viewer.pdfjs = pdfjs;
Viewer.reviewTool = reviewTool;

const notice = document.getElementById('notice');

async function answered(res) {
  const answer = await res.json();
  if (!res.ok) throw new Error(answer.error);
  return answer;
}

const call = async (method, body) => answered(await fetch(reviews, {
  method,
  headers: body ? { 'content-type': 'application/json' } : {},
  body: body ? JSON.stringify(body) : undefined,
}));

// A comment as the server keeps it, as the viewer takes it.
const shown = (kept) => ({ id: kept.id, time: kept.at, fileHash: kept.file_sha256, anchor: kept.anchor, body: kept.body, resolved: kept.resolved });

// What was written by hand as the server keeps it, with its picture, as
// the viewer takes it.
async function written(kept) {
  const res = await fetch(`${handwriting}?picture=${kept.id}`);
  if (!res.ok) throw new Error((await res.json()).error);
  return { id: kept.id, time: kept.at, fileHash: kept.file_sha256, picture: await res.blob() };
}

// A path the file names, relative to its own directory or to the project,
// is another file this server shows: as a page for a link, as it is for
// an image. A path that leaves the project names nothing here.
const links = {
  resolveLink(destination, type) {
    const [, path, query = '', fragment = ''] = /^([^?#]*)(\?[^#]*)?(#.*)?$/.exec(destination);
    if (path === '') return undefined;
    const steps = path.startsWith('/') ? [] : name.split('/').slice(0, -1);
    for (const step of path.split('/')) {
      if (step === '' || step === '.') continue;
      if (step !== '..') steps.push(decodeURIComponent(step));
      else if (steps.pop() === undefined) return undefined;
    }
    return files + (type === 'image' ? 'raw/' : 'view/') + steps.map(encodeURIComponent).join('/') + query + fragment;
  },
};

const answer = await call('GET');
let comments = answer.comments.map(shown);
let handwritings = await Promise.all((await answered(await fetch(handwriting))).handwritings.map(written));
const viewer = await Viewer.show(document.getElementById('place'), { name, kind, hash: answer.file_sha256, url: raw }, comments, { commenting: true, resolving: true, copying: true, handwriting: true }, links, handwritings);

// What the human did is kept by the server first; the viewer is given
// what is kept then.
const kept = (what, change, give) => async (signal) => {
  try {
    await change(signal);
    notice.textContent = '';
  } catch (err) {
    notice.textContent = `${what} could not be saved: ${err.message}`;
  }
  give();
};
const comment = (change) => kept('The comment', async (signal) => { comments = await change(signal); }, () => viewer.setComments(comments));
const handwritten = (change) => kept('What was written by hand', async (signal) => { handwritings = await change(signal); }, () => viewer.setHandwritings(handwritings));
const replaced = (saved) => comments.map((one) => (one.id === saved.id ? shown(saved) : one));
viewer.on({
  commentAdded: comment(async ({ anchor, body }) => [...comments, shown(await call('POST', { anchor, body }))]),
  commentRevised: comment(async ({ id, body }) => replaced(await call('PATCH', { id, body }))),
  commentResolved: comment(async ({ id, resolved }) => replaced(await call('PATCH', { id, resolved }))),
  commentRemoved: comment(async ({ id }) => {
    await call('DELETE', { id });
    return comments.filter((one) => one.id !== id);
  }),
  unsavedCommentChanged() {},
  handwritingAdded: handwritten(async ({ picture }) => [
    ...handwritings,
    await written(await answered(await fetch(`${handwriting}?file_sha256=${answer.file_sha256}`, { method: 'POST', headers: { 'content-type': picture.type }, body: picture }))),
  ]),
  handwritingRemoved: handwritten(async ({ id }) => {
    await answered(await fetch(`${handwriting}?id=${id}`, { method: 'DELETE' }));
    return handwritings.filter((one) => one.id !== id);
  }),
  unsavedHandwritingChanged() {},
});
