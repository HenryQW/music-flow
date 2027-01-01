// Ask before the page leaves with changes that are not saved. A control changed when
// it differs from what the page came with. The server marks a form with data-unsaved
// when that is not saved either, as after an action that failed. Lock and Exclude save
// themselves, and htmx forms do not leave the page.
const lostText = 'You changed something on this page that is not saved. Leave the page and lose it?';
let leaving = false;
function changed(control) {
  if (control.disabled || control.matches('[data-policy-flag], [type="hidden"], [type="password"], button')) return false;
  if (control.type === 'checkbox' || control.type === 'radio') return control.checked !== control.defaultChecked;
  if (control.type === 'select-one') return control.selectedIndex !== Math.max(0, Array.from(control.options).findLastIndex(function (option) { return option.defaultSelected; }));
  return 'defaultValue' in control && control.value !== control.defaultValue;
}
function unsaved(except) {
  return Array.from(document.querySelectorAll('form[method="post"]:not([hx-post])')).some(function (form) {
    return form !== except && (form.hasAttribute('data-unsaved') || Array.from(form.elements).some(changed));
  });
}
function leave(event) {
  leaving = confirm(lostText);
  if (!leaving) { event.preventDefault(); event.stopPropagation(); }
}
document.addEventListener('click', function (event) {
  const link = event.target.closest('a[href]');
  if (!link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || link.target && link.target !== '_self' || link.hasAttribute('download')) return;
  const here = link.hash && link.href.split('#')[0] === location.href.split('#')[0];
  if (!here && unsaved()) leave(event);
}, true);
// A form takes its own changes with it, and the QQ Music form those of the review.
document.addEventListener('submit', function (event) {
  const form = event.target;
  const own = form.id === 'qqmusic-selection' ? document.getElementById('review-form') : form;
  if (!form.hasAttribute('hx-post') && unsaved(own)) leave(event);
}, true);
window.addEventListener('submit', function (event) { if (!event.defaultPrevented) leaving = true; });
window.addEventListener('pageshow', function () { leaving = false; });
window.addEventListener('beforeunload', function (event) { if (!leaving && unsaved()) event.preventDefault(); });

// Show controls that need this script, such as drag handles.
document.documentElement.classList.add('js');

// Do not poll a hidden page. The server removes polling when work stops.
document.addEventListener('htmx:before:request', function (event) {
  if (document.hidden && event.target.hasAttribute('hx-get')) event.preventDefault();
});
// Carry open details into a refreshed Songs list or Overview. Use the new forms and revisions.
document.addEventListener('htmx:before:swap', function (event) {
  for (const {target, fragment} of event.detail.tasks) {
    if (target?.id !== 'job-list' && target?.id !== 'overview-live') continue;
    for (const tools of target.querySelectorAll('details[id][open]')) {
      const next = fragment.getElementById(tools.id);
      if (next) next.open = true;
    }
  }
});
// Ordinary forms work without this enhancement. Disable duplicate submissions.
// htmx queues its own requests, and disabling a focused button would lose focus.
// Buttons are disabled after the browser has read the form: a disabled submit
// button would drop its name and value from the request.
document.addEventListener('submit', function (event) {
  const form = event.target;
  if (form.hasAttribute('hx-post')) return;
  if (form.dataset.submitting) { event.preventDefault(); return; }
  form.dataset.submitting = 'true';
  const submitter = event.submitter;
  setTimeout(function () {
    form.querySelectorAll('button').forEach(function (button) { button.disabled = true; });
    if (submitter && submitter.dataset.busy) {
      submitter.dataset.label = submitter.innerHTML;
      submitter.textContent = submitter.dataset.busy;
    }
  });
});
function release(form) {
  delete form.dataset.submitting;
  form.querySelectorAll('button').forEach(function (button) {
    button.disabled = false;
    if (button.dataset.label) { button.innerHTML = button.dataset.label; delete button.dataset.label; }
  });
}
window.addEventListener('pageshow', function () {
  document.querySelectorAll('form[data-submitting]').forEach(release);
});

// Select only visible saved reviews in the initial preview form.
const initialSelection = document.querySelector('[data-initial-selection]');
if (initialSelection) {
  const tools = initialSelection.querySelector('[data-initial-selection-tools]');
  const count = tools.querySelector('[data-initial-count]');
  function members() {
    return Array.from(initialSelection.querySelectorAll('input[type="checkbox"][name="member"][data-initial-member]:not(:disabled)'));
  }
  function updateCount() {
    count.textContent = members().filter(function (member) { return member.checked; }).length + ' selected';
  }
  function setVisible(checked) {
    members().forEach(function (member) {
      if (member.getClientRects().length && getComputedStyle(member).visibility === 'visible') member.checked = checked;
    });
    updateCount();
  }
  tools.querySelector('[data-initial-select-all]').addEventListener('click', function () { setVisible(true); });
  tools.querySelector('[data-initial-clear]').addEventListener('click', function () { setVisible(false); });
  initialSelection.addEventListener('change', updateCount);
  window.addEventListener('pageshow', updateCount);
  updateCount();
  tools.hidden = false;
}

// Sort metadata sources with a mouse, pen, touch or keyboard. Each row carries
// its hidden order field, so submitting the form saves the order on screen.
// The server returns the saved list, also after a rejected order.
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)');
let sorting = null;

function sources(list) {
  return Array.from(list.children, function (item) { return item.dataset.source; });
}
function rank(item) {
  return Array.prototype.indexOf.call(item.parentElement.children, item) + 1;
}
// Move a neighbour across the item, not the item itself: a moved node loses
// keyboard focus and pointer capture.
function step(item, direction) {
  const other = direction < 0 ? item.previousElementSibling : item.nextElementSibling;
  if (!other) return false;
  if (direction < 0) item.after(other); else item.before(other);
  return true;
}
// Put rows in the given order, keeping the row that has focus in place.
function arrange(list, order) {
  const keep = list.contains(document.activeElement) ? document.activeElement.closest('li') : null;
  order.forEach(function (name, i) {
    const want = Array.from(list.children).find(function (item) { return item.dataset.source === name; });
    while (list.children[i] !== want) {
      if (want !== keep) list.children[i].before(want); else keep.after(list.children[i]);
    }
  });
}
// Change the row order, then slide each row from its previous place on screen
// to its new one. The row under the pointer is placed by the pointer instead.
function slide(list, change, except) {
  const rows = Array.from(list.children).filter(function (row) { return row !== except; });
  const first = rows.map(function (row) { return row.getBoundingClientRect().top; });
  change();
  if (reducedMotion.matches) return;
  rows.forEach(function (row, i) {
    row.getAnimations().forEach(function (animation) { animation.cancel(); });
    const offset = first[i] - row.getBoundingClientRect().top;
    if (offset) row.animate([{ transform: 'translateY(' + offset + 'px)' }, { transform: 'none' }], { duration: 180, easing: 'cubic-bezier(.2, 0, 0, 1)' });
  });
}
function busy(form) {
  return sorting || form.dataset.pending || form.classList.contains('htmx-request');
}
function begin(item, keyboard) {
  const list = item.parentElement;
  sorting = { item: item, list: list, form: list.closest('form'), before: sources(list), keyboard: keyboard };
  item.classList.add('is-dragging');
  list.classList.add('is-sorting');
}
// Drop the lifted row, or cancel and restore the order from the start of the sort.
// A changed order is saved after the rows have settled.
function finish(commit) {
  const s = sorting;
  sorting = null;
  if (s.cleanup) s.cleanup();
  s.item.classList.remove('is-dragging');
  s.list.classList.remove('is-sorting');
  slide(s.list, function () {
    s.item.style.transform = '';
    if (!commit) arrange(s.list, s.before);
  });
  const name = s.item.dataset.source;
  const where = 'position ' + rank(s.item) + ' of ' + s.list.children.length;
  if (!commit) {
    priorityStatus('Reorder cancelled. ' + name + ' is back at ' + where + '.');
    return;
  }
  if (sources(s.list).join('\n') === s.before.join('\n')) {
    priorityStatus(name + ' dropped at ' + where + '. The order is unchanged.');
    return;
  }
  priorityStatus(name + ' dropped at ' + where + '. Saving.');
  s.form.dataset.pending = 'true';
  const moving = s.list.getAnimations({ subtree: true }).map(function (animation) { return animation.finished; });
  Promise.allSettled(moving).then(function () {
    delete s.form.dataset.pending;
    s.form.requestSubmit();
  });
}

document.addEventListener('pointerdown', function (event) {
  const handle = event.target.closest('.drag-handle');
  if (!handle || !event.isPrimary || event.button !== 0 || busy(handle.form)) return;
  event.preventDefault();
  const item = handle.closest('li');
  const list = item.parentElement;
  const base = list.firstElementChild.offsetTop;
  const start = item.offsetTop - base;
  const startY = event.pageY;
  begin(item, false);
  function move(event) {
    if (event.pointerId !== sorting.pointer) return;
    // Keep the row under the pointer, within the list.
    const height = Array.from(list.children).reduce(function (sum, row) { return sum + row.offsetHeight; }, 0);
    const top = Math.min(Math.max(start + event.pageY - startY, 0), height - item.offsetHeight);
    // The row belongs after every other row whose middle is above its top edge.
    let index = 0;
    let edge = 0;
    Array.from(list.children).forEach(function (row) {
      if (row === item) return;
      if (edge + row.offsetHeight / 2 <= top) index++;
      edge += row.offsetHeight;
    });
    if (index !== rank(item) - 1) {
      slide(list, function () {
        while (rank(item) - 1 < index) step(item, 1);
        while (rank(item) - 1 > index) step(item, -1);
      }, item);
    }
    item.style.transform = 'translateY(' + (top - (item.offsetTop - base)) + 'px)';
  }
  function end(event) {
    if (event.pointerId === sorting.pointer) finish(event.type === 'pointerup');
  }
  sorting.pointer = event.pointerId;
  sorting.cleanup = function () {
    document.removeEventListener('pointermove', move);
    document.removeEventListener('pointerup', end);
    document.removeEventListener('pointercancel', end);
  };
  // Follow the pointer on the document, which also receives captured touch events.
  document.addEventListener('pointermove', move);
  document.addEventListener('pointerup', end);
  document.addEventListener('pointercancel', end);
});

// From the keyboard: Space or Enter picks up and drops, the arrow keys move and
// Escape cancels. Escape also cancels a pointer drag.
document.addEventListener('keydown', function (event) {
  if (sorting && !sorting.keyboard) {
    if (event.key === 'Escape') { event.preventDefault(); finish(false); }
    return;
  }
  const handle = event.target.closest && event.target.closest('.drag-handle');
  if (!handle) return;
  const item = handle.closest('li');
  const name = item.dataset.source;
  const count = item.parentElement.children.length;
  if (!sorting) {
    if (event.key !== ' ' && event.key !== 'Enter') return;
    event.preventDefault();
    if (busy(handle.form)) return;
    begin(item, true);
    priorityStatus(name + ' picked up at position ' + rank(item) + ' of ' + count + '. Press the up and down arrow keys to move it, Space to drop it or Escape to cancel.');
    return;
  }
  if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
    event.preventDefault();
    let moved = false;
    slide(item.parentElement, function () { moved = step(item, event.key === 'ArrowUp' ? -1 : 1); });
    priorityStatus(name + ', position ' + rank(item) + ' of ' + count + (moved ? '.' : '. It cannot move further.'));
  } else if (event.key === ' ' || event.key === 'Enter') {
    event.preventDefault();
    finish(true);
  } else if (event.key === 'Escape') {
    event.preventDefault();
    finish(false);
  }
});
// Leaving a lifted handle cancels its keyboard sort.
document.addEventListener('focusout', function (event) {
  if (sorting && sorting.keyboard && event.target === sorting.item.querySelector('.drag-handle')) finish(false);
});
function priorityStatus(text) {
  document.getElementById('priority-status').textContent = text;
}
document.addEventListener('htmx:after:request', function (event) {
  const form = event.target;
  if (form.id !== 'priority') return;
  const status = event.detail.ctx.response.status;
  if (status < 400) priorityStatus('Order saved.');
  else if (status === 400) priorityStatus('Order not saved. The saved order is shown.');
  else restore(form, 'Order not saved (error ' + status + '). Reload the page or sign in again.');
});
document.addEventListener('htmx:error', function (event) {
  if (event.target.id === 'priority') restore(event.target, 'Order not saved: the server could not be reached.');
});
// Without a replacement list the page still shows the unsaved order.
function restore(form, text) {
  const list = form.querySelector('ol');
  slide(list, function () { arrange(list, form.dataset.saved.split('\n')); });
  form.querySelector('.alert')?.remove();
  priorityStatus(text + ' The saved order is restored.');
}

// The refusal keeps the submitted text on screen. A copied address opens the saved review.
const savedReview = document.getElementById('saved-review');
if (savedReview) history.replaceState(null, '', savedReview.href + location.hash);

const matchPanel = document.getElementById('manual-match');
if (matchPanel) {
  const title = document.getElementById('match-title');
  const status = document.getElementById('match-status');
  const undo = document.getElementById('match-undo');
  const tools = matchPanel.querySelector('.match-tools');
  const form = matchPanel.closest('form');
  let previous = null;
  let pending = false;

  const artist = document.getElementById('match-artist');
  const attempts = document.querySelectorAll('[data-attempt-store]');
  function refreshAttempts() {
    let available = false;
    for (const button of attempts) {
      const usesTitle = button.dataset.attemptTitle !== '';
      const usesArtist = button.dataset.attemptArtist !== '';
      button.hidden = usesTitle === title.disabled || usesArtist === artist.disabled;
      available ||= !button.hidden;
    }
    const help = document.getElementById('attempt-search-help');
    if (help) help.hidden = !available;
  }
  refreshAttempts();
  title.addEventListener('change', refreshAttempts);
  artist.addEventListener('change', refreshAttempts);
  for (const button of attempts) {
    button.addEventListener('click', function () {
      if (pending || button.hidden) return;
      title.value = button.dataset.attemptTitle;
      artist.value = button.dataset.attemptArtist;
      previous = null;
      refreshShortcuts();
      const store = button.dataset.attemptStore;
      if (store) {
        form.elements.store.value = store;
        form.elements.by.value = 'artist';
      }
      form.requestSubmit(document.getElementById(store ? 'lookup-button' : 'recording-search-button'));
    });
  }

  function hasBracketedText(value) {
    const opening = '([（［【';
    const closing = ')]）］】';
    const stack = [];
    let valid = true;
    for (const char of value) {
      const index = opening.indexOf(char);
      if (index >= 0) {
        if (!stack.length) valid = true;
        stack.push(closing[index]);
      } else if (stack.length && closing.includes(char)) {
        if (stack[stack.length - 1] !== char) valid = false;
        else {
          stack.pop();
          if (!stack.length && valid) return true;
        }
      }
    }
    return false;
  }
  function refreshShortcuts() {
    const chinese = /\p{Script=Han}/u.test(title.value) && !/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(title.value);
    const brackets = hasBracketedText(title.value);
    tools.querySelectorAll('[data-match-operation]').forEach(function (button) {
      button.hidden = button.dataset.matchOperation === 'strip-brackets' ? !brackets : !chinese;
    });
    undo.hidden = previous === null;
    tools.hidden = title.disabled || (!chinese && !brackets && undo.hidden);
  }
  title.addEventListener('input', function () {
    previous = null;
    status.textContent = '';
    refreshShortcuts();
  });
  title.addEventListener('change', refreshShortcuts);
  window.addEventListener('pageshow', refreshShortcuts);
  refreshShortcuts();
  undo.addEventListener('click', function () {
    if (pending || previous === null) return;
    title.value = previous;
    previous = null;
    refreshShortcuts();
    title.focus();
    status.textContent = 'Previous search title restored.';
  });
  form.addEventListener('submit', function (event) {
    if (pending) {
      event.preventDefault();
      event.stopPropagation();
      status.textContent = 'Wait for the shortcut to finish before submitting.';
    }
  });
  matchPanel.addEventListener('click', async function (event) {
    const button = event.target.closest('[data-match-operation]');
    if (!button || button.hidden || pending) return;
    const before = title.value;
    const controls = matchPanel.querySelectorAll('.match-tools button');
    pending = true;
    controls.forEach(function (control) { control.disabled = true; });
    status.textContent = 'Updating title…';
    try {
      const response = await fetch('/review/match-term', {
        method: 'POST', redirect: 'error',
        body: new URLSearchParams({ csrf: form.elements.csrf.value, value: before, operation: button.dataset.matchOperation })
      });
      if (!response.headers.get('Content-Type')?.startsWith('text/plain')) throw new Error('Reload Review and try again.');
      const result = await response.text();
      if (!response.ok) throw new Error(result.trim());
      if (title.value !== before) {
        status.textContent = 'Kept your newer title edit.';
      } else if (result === before) {
        status.textContent = 'The title already has this spelling.';
      } else {
        previous = before;
        title.value = result;
        status.textContent = 'Title updated. Check it before searching.';
      }
    } catch (error) {
      status.textContent = error instanceof TypeError ? 'Could not apply the shortcut. Reload Review and try again.' : error.message;
    } finally {
      pending = false;
      controls.forEach(function (control) { control.disabled = false; });
      refreshShortcuts();
      if (button.hidden && document.activeElement === document.body) title.focus();
    }
  });
  const outcome = matchPanel.querySelector('[data-match-outcome]');
  if (outcome && !document.querySelector('[role="alert"]') && !location.hash) {
    const section = document.getElementById(outcome.hash.slice(1));
    if (section) {
      section.tabIndex = -1;
      section.focus();
    }
  }
}

// Each click saves only its own field. Serialize clicks so each uses the previous write's revision.
const policyEditor = document.querySelector('[data-policy-editor]');
if (policyEditor) {
  const form = policyEditor.closest('form');
  const revision = form?.elements.namedItem('revision');
  let queue = Promise.resolve();
  let pending = 0;
  policyEditor.querySelectorAll('[data-policy-flag]').forEach(control => { control.disabled = false; });

  form?.addEventListener('submit', function (event) {
    if (pending) {
      event.preventDefault();
      event.stopPropagation();
      policyEditor.querySelector('[aria-busy="true"]')?.focus();
    }
  }, true);
  policyEditor.addEventListener('click', function (event) {
    if (event.target.matches('[data-policy-flag][aria-busy="true"]')) event.preventDefault();
  });
  policyEditor.addEventListener('change', function (event) {
    const control = event.target;
    if (!control.matches('[data-policy-flag]')) return;
    const field = control.closest('[data-policy-field]');
    const key = field.dataset.policyField;
    const flag = control.dataset.policyFlag;
    const enabled = control.checked;
    const status = field.querySelector('[role="status"]');
    const params = new URLSearchParams({csrf: policyEditor.dataset.csrf, id: policyEditor.dataset.job, field: key, flag, enabled});
    const input = document.getElementById('field-' + key);
    if (input && flag === 'lock' && enabled) params.set(key, input.value);
    pending++;
    control.setAttribute('aria-busy', 'true');
    status.textContent = '';
    queue = queue.then(async function () {
      params.set('revision', policyEditor.dataset.revision);
      try {
        const response = await fetch('/review/field-policy', {method: 'POST', redirect: 'error', body: params});
        if (!response.ok) throw new Error((await response.text()).trim());
        const saved = await response.json();
        if (saved.revision !== Number(params.get('revision')) + 1) throw new Error('Unexpected revision. Copy unsaved edits before reloading.');
        policyEditor.dataset.revision = String(saved.revision);
        if (revision && revision.value === params.get('revision')) revision.value = String(saved.revision);
        const set = policyEditor.querySelector('[data-controls-set]');
        if (set) set.textContent = saved.set;
        const locked = flag === 'lock' && document.querySelector('[data-locked="' + key + '"]');
        if (locked) locked.hidden = !enabled;
        if (flag === 'exclude') {
          const term = document.querySelectorAll('[data-match-field]');
          for (const input of term) {
            if (input.dataset.matchField === key.toUpperCase()) {
              input.disabled = saved.excluded;
              input.parentElement.querySelector('[data-excluded-hint]').hidden = !saved.excluded;
              input.dispatchEvent(new Event('change'));
            }
          }
        }
      } catch (error) {
        control.checked = !enabled;
        status.textContent = error instanceof TypeError ? 'Save unconfirmed. Copy unsaved edits before reloading.' : error.message;
      } finally {
        control.removeAttribute('aria-busy');
        pending--;
      }
    });
  });
}

// Keep the displayed proposal origin and details aligned with unsaved edits.
const reviewFields = document.querySelectorAll('[data-review-field]');
function originSign(origin) {
  if (origin.includes('MusicBrainz')) return 'musicbrainz';
  if (origin.includes('iTunes')) return 'itunes';
  if (origin === 'By hand') return 'hand';
  if (origin === 'Missing') return 'none';
  return origin.includes('file') ? 'file' : 'saved';
}
function updateReviewOrigins(row, initialValue, initialOrigin) {
  const input = row.querySelector('textarea');
  const origin = !input.value.trim() ? 'Missing' : input.value === initialValue ? initialOrigin :
    input.value === row.dataset.savedValue ? row.dataset.savedOrigin :
    input.value === row.dataset.defaultValue ? row.dataset.defaultOrigin : 'By hand';
  const label = row.querySelector('.origin');
  label.textContent = origin;
  row.querySelector('.source-changed').hidden = input.value === row.dataset.fileValue;
  row.querySelector('.source use').setAttribute('href', '#source-' + originSign(origin));
  const review = row.querySelector('[data-itunes-review]');
  if (review) review.hidden = input.value === review.dataset.catalogueValue;
  const detailOrigin = document.querySelector('[data-source-origin="' + row.dataset.key + '"]');
  const detailValue = document.querySelector('[data-source-value="' + row.dataset.key + '"]');
  detailOrigin.textContent = origin;
  detailValue.textContent = input.value || 'Missing';
  const origins = new Set(Array.from(reviewFields, function (field) {
    return field.querySelector('.origin').textContent;
  }));
  const summary = document.querySelector('[data-source-origins]');
  if (summary) {
    const origin = origins.size > 1 ? 'Mixed proposal origins' : Array.from(origins)[0];
    summary.textContent = origin && origin !== 'From the file' ? ' · ' + origin : '';
  }
}
// Name only the values that are still missing. See missingWords in review_page.go.
function updateMissing() {
  const points = document.querySelector('.open-points');
  if (!points) return;
  const names = [];
  for (const row of reviewFields) {
    const point = points.querySelector('[data-missing="' + row.dataset.key + '"]');
    const value = row.querySelector('textarea').value.trim();
    const missing = !value;
    if (point) point.hidden = !missing;
    for (const agree of points.querySelectorAll('[data-field="' + row.dataset.key + '"]')) {
      agree.hidden = value === agree.dataset.agrees || value === agree.dataset.kept;
    }
    if (missing) {
      names.push(row.querySelector('label').firstChild.textContent);
      if (names.length === 1) {
        for (const link of document.querySelectorAll('[data-missing-first]')) {
          link.href = '#field-' + row.dataset.key;
          link.textContent = 'Enter ' + names[0];
        }
      }
    }
  }
  const open = points.querySelector('li:not([hidden])') !== null;
  points.hidden = !open;
  const approve = document.querySelector('[formaction="/approve/next"]');
  approve.classList.toggle('btn-primary', !open);
  approve.classList.toggle('btn-secondary', open);
  for (const line of document.querySelectorAll('[data-missing-line]')) {
    line.textContent = names.length < 2 ? names.join('') + ' is missing' :
      names.slice(0, -1).join(', ') + ' and ' + names.at(-1) + ' are missing';
    if (line.parentElement.tagName === 'H2') line.hidden = !names.length;
  }
  for (const part of document.querySelectorAll('[data-missing-some]')) part.hidden = !names.length;
  for (const part of document.querySelectorAll('[data-missing-none]')) part.hidden = names.length > 0;
}
const followFields = Array.from(reviewFields, function (row) {
  const input = row.querySelector('textarea');
  const initialOrigin = row.querySelector('.origin').textContent;
  const follow = function () { updateReviewOrigins(row, input.defaultValue, initialOrigin); };
  input.addEventListener('input', function () { follow(); updateMissing(); });
  return follow;
});
// After Back or a reload the browser puts the typed text in the fields without an
// input event.
window.addEventListener('pageshow', function () {
  for (const follow of followFields) follow();
  updateMissing();
});

// A refused approval is the answer to a form, so a reload or Back cannot show it
// again. Keep its text in this entry of the tab, at the address of the song. Only
// text: a consent or another choice needs a person again.
const approval = document.getElementById('review-form');
if (approval) {
  const revision = approval.elements.revision.value;
  const typed = function (control) { return control && /^(textarea|text|url|search)$/.test(control.type); };
  const kept = history.state;
  let refusal = '';
  const keep = function (address) {
    const texts = Array.from(approval.elements).filter(function (control) { return control.name && typed(control); })
      .map(function (control) { return [control.name, control.value]; });
    history.replaceState({refusal: refusal, revision: revision, texts: texts}, '', address);
  };
  if (location.pathname === '/approve' || location.pathname === '/approve/next') {
    refusal = document.querySelector('.alert-danger p').textContent;
    keep('/review?id=' + approval.elements.id.value);
  } else if (kept?.refusal && kept.revision === revision) {
    refusal = kept.refusal;
    for (const [name, text] of kept.texts) {
      const control = approval.elements[name];
      if (typed(control)) control.value = text;
    }
    const alert = document.getElementById('kept-refusal');
    alert.querySelector('p').textContent = refusal;
    alert.setAttribute('role', 'alert');
    alert.hidden = false;
  }
  // Later edits count too. A link inside the page makes a new entry without the
  // text, and Back from it leads to an entry with an older one.
  if (refusal) {
    document.addEventListener('input', function () { keep(); });
    window.addEventListener('hashchange', function () { keep(); });
  }
}

// Reveal fragment targets inside collapsed review disclosures.
function revealFragment(hash) {
  if (!hash || hash === '#') return;
  let id;
  try { id = decodeURIComponent(hash.slice(1)); } catch { return; }
  const target = document.getElementById(id);
  for (let parent = target?.parentElement; parent; parent = parent.parentElement) {
    if (parent.tagName === 'DETAILS') parent.open = true;
  }
}
revealFragment(location.hash);
// A page that opens at one of its parts, with an error, or with the result of an
// action on a review, has its focus there. A song that needs only a value has it on
// the link to the empty field. The field itself is below the title and the reason,
// and on a phone its focus opens the keyboard.
const opened = location.hash.length > 1 ? document.getElementById(location.hash.slice(1)) :
  document.querySelector('.alert-danger[role="alert"]') || location.pathname.startsWith('/review/') && document.querySelector('.alert-notice[role="status"]');
const firstAction = location.hash.length > 1 ? null : document.querySelector('[data-first-action]');
if (opened && document.activeElement === document.body && !document.querySelector('[autofocus]')) {
  if (opened.tabIndex < 0) opened.tabIndex = -1;
  opened.focus();
} else if (firstAction && document.activeElement === document.body) {
  firstAction.focus({ preventScroll: true });
}
window.addEventListener('hashchange', function () { revealFragment(location.hash); });
document.addEventListener('click', function (event) {
  const link = event.target.closest('a[href^="#"]');
  if (link) revealFragment(link.hash);
});

// Keep licensed QQ text in its own request. Copy current review inputs when
// that request is submitted, so a selection also saves the editor's core edits.
document.addEventListener('formdata', function (event) {
  if (!event.target.matches('form#qqmusic-selection')) return;
  const review = document.querySelector('form[action="/approve"]');
  if (!review) return;
  const values = new FormData(review);
  for (const name of new Set(values.keys())) {
    event.formData.delete(name);
    for (const value of values.getAll(name)) event.formData.append(name, value);
  }
});

// A cover can be missing after the source changed. Say so in words.
for (const cover of document.querySelectorAll('[data-cover]')) {
  const missing = function () {
    cover.hidden = true;
    cover.closest('figure').querySelector('[data-cover-missing]').hidden = false;
  };
  if (cover.complete && !cover.naturalWidth) missing();
  else cover.addEventListener('error', missing);
}
