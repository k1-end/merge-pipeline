'use strict';

const clock = document.getElementById('server-clock');
if (clock) {
    const clockFormat = new Intl.DateTimeFormat('en', {
        timeZone: clock.dataset.timeZone, weekday: 'short', month: 'short', day: 'numeric',
        hour: '2-digit', minute: '2-digit', second: '2-digit', timeZoneName: 'short',
    });
    const tick = () => { clock.textContent = clockFormat.format(new Date()); };
    setInterval(tick, 1000);
    tick();
}

document.addEventListener('submit', (event) => {
    if (event.target.dataset.confirm && !window.confirm(event.target.dataset.confirm)) event.preventDefault();
});

const queue = document.getElementById('queue-panel');
if (queue) {
    const tbody = document.getElementById('queue-jobs');
    const summary = document.getElementById('queue-summary');
    const headers = { Accept: 'application/json' };
    const csrf = document.querySelector('meta[name="csrf-token"]').content;
    let pending = false;
    const cancel = async (job, button) => {
        button.disabled = true;
        try {
            const url = queue.dataset.cancel.replace(/(?::|%3A)id/, encodeURIComponent(job.id));
            const response = await fetch(url, { method: 'POST', headers: { ...headers, 'X-CSRF-TOKEN': csrf } });
            if (!response.ok) throw new Error('Could not cancel this review.');
            button.disabled = false;
            await refresh(true);
        } catch {
            summary.textContent = 'Could not cancel this review.';
            button.disabled = false;
        }
    };
    const refresh = async (replaceFocused = false) => {
        if (pending || document.hidden) return;
        pending = true;
        try {
            const response = await fetch(queue.dataset.url, { headers, signal: AbortSignal.timeout(4000) });
            if (!response.ok) throw new Error('Queue unavailable');
            const { jobs, counts, broker } = await response.json();
            const detail = broker.available ? `${broker.workers} reporting workers · ${broker.queues.default.waiting} waiting (default) · ${broker.queues['size-labeling'].waiting} waiting (size labels)` : 'Redis metrics unavailable';
            summary.textContent = `${counts.pending || 0} pending · ${counts.processing || 0} running · ${detail}`;
            const rows = document.createDocumentFragment();
            for (const job of jobs) {
                const row = rows.appendChild(document.createElement('tr'));
                for (const item of [job.operation, `#${job.subject_id}`, job.status]) row.insertCell().textContent = item;
                const cell = row.insertCell();
                if (job.operation === 'review') {
                    const button = cell.appendChild(document.createElement('button'));
                    button.className = 'secondary';
                    button.textContent = 'Cancel review';
                    button.addEventListener('click', () => cancel(job, button));
                }
            }
            if (!jobs.length) {
                const cell = rows.appendChild(document.createElement('tr')).insertCell();
                cell.colSpan = 4;
                cell.textContent = 'No pending or running jobs.';
            }
            if (replaceFocused || !tbody.contains(document.activeElement)) tbody.replaceChildren(rows);
        } catch {
            summary.textContent = 'Queue status is temporarily unavailable.';
        } finally {
            pending = false;
        }
    };
    setInterval(() => refresh(), 5000);
    refresh();
}
