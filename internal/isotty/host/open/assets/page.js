// The page isotty shows a file in: the annone viewer, with the comments
// kept by the server that served this page.
import { Viewer } from './annone.js';

const { name, kind, raw, reviews, files, pdfjs } = document.body.dataset;
Viewer.pdfjs = pdfjs;

const notice = document.getElementById('notice');

async function call(method, body) {
  const res = await fetch(reviews, {
    method,
    headers: body ? { 'content-type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  const answer = await res.json();
  if (!res.ok) throw new Error(answer.error);
  return answer;
}

// A comment as the server keeps it, as the viewer takes it.
const shown = (kept) => ({ id: kept.id, time: kept.at, fileHash: kept.file_sha256, anchor: kept.anchor, body: kept.body, resolved: kept.resolved });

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
const viewer = await Viewer.show(document.getElementById('place'), { name, kind, hash: answer.file_sha256, url: raw }, comments, { commenting: true, resolving: true, copying: true }, links);

// What the human did is kept by the server first; the viewer is given the
// comments as they are kept then.
const kept = (change) => async (signal) => {
  try {
    comments = await change(signal);
    notice.textContent = '';
  } catch (err) {
    notice.textContent = 'The comment could not be saved: ' + err.message;
  }
  viewer.setComments(comments);
};
const replaced = (saved) => comments.map((comment) => (comment.id === saved.id ? shown(saved) : comment));
viewer.on({
  addition: kept(async ({ anchor, body }) => [...comments, shown(await call('POST', { anchor, body }))]),
  revision: kept(async ({ id, body }) => replaced(await call('PATCH', { id, body }))),
  resolution: kept(async ({ id, resolved }) => replaced(await call('PATCH', { id, resolved }))),
  removal: kept(async ({ id }) => {
    await call('DELETE', { id });
    return comments.filter((comment) => comment.id !== id);
  }),
  draft() {},
});
