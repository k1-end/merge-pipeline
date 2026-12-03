import { useEffect, useState } from 'react';

const jsonHeaders = { Accept: 'application/json' };

export default function LiveQueue({ initialJobs, queueUrl, cancelUrl, csrf }) {
    const [snapshot, setSnapshot] = useState(null);
    const [offline, setOffline] = useState(false);
    const [cancelling, setCancelling] = useState(null);
    const [notice, setNotice] = useState(null);
    const [refresh, setRefresh] = useState(0);

    useEffect(() => {
        if (cancelling) return;

        const controller = new AbortController();
        let busy = false;

        async function poll() {
            if (document.hidden || busy) return;

            busy = true;
            try {
                const response = await fetch(queueUrl, {
                    headers: jsonHeaders,
                    signal: AbortSignal.any([controller.signal, AbortSignal.timeout(4000)]),
                });
                if (!response.ok) throw new Error('Queue unavailable');

                const data = await response.json();
                if (!controller.signal.aborted) {
                    setSnapshot(data);
                    setOffline(false);
                }
            } catch {
                if (!controller.signal.aborted) setOffline(true);
            } finally {
                busy = false;
            }
        }

        poll();
        const timer = setInterval(poll, 5000);
        document.addEventListener('visibilitychange', poll);
        return () => {
            controller.abort();
            clearInterval(timer);
            document.removeEventListener('visibilitychange', poll);
        };
    }, [queueUrl, cancelling, refresh]);

    async function cancel(job) {
        setCancelling(job.id);
        setNotice(null);
        try {
            const response = await fetch(cancelUrl.replace('__task__', encodeURIComponent(job.id)), {
                method: 'POST',
                headers: { ...jsonHeaders, 'X-CSRF-TOKEN': csrf },
                signal: AbortSignal.timeout(10000),
            });
            if (!response.ok && response.status !== 409) throw new Error('Cancellation failed');

            const { message } = await response.json();
            setNotice({ message, error: !response.ok });
        } catch {
            setNotice({ message: 'Could not cancel this review.', error: true });
        } finally {
            setCancelling(null);
            setRefresh((value) => value + 1);
        }
    }

    const jobs = snapshot?.jobs ?? initialJobs;
    const broker = snapshot?.broker;

    return (
        <section className="card" aria-labelledby="queue-title">
            <div className="card-header">
                <h2 id="queue-title">Live queue</h2>
            </div>
            <div className="card-body">
                <p className="text-body-secondary small mb-2" role="status">
                    {offline ? 'Queue status is temporarily unavailable.' : snapshot
                        ? `${snapshot.counts.pending ?? 0} pending · ${snapshot.counts.processing ?? 0} running · ${broker.available
                            ? `${broker.workers} reporting workers · ${broker.queues.default.waiting} waiting (default) · ${broker.queues['size-labeling'].waiting} waiting (size labels)`
                            : 'Redis metrics unavailable'}`
                        : 'Connecting to live queue…'}
                </p>
                {notice && <p className={notice.error ? 'text-danger' : 'text-success'} role={notice.error ? 'alert' : 'status'}>{notice.message}</p>}
                <div className="table-responsive">
                    <table className="table table-hover align-middle mb-0">
                        <thead><tr><th scope="col">Operation</th><th scope="col">Record</th><th scope="col">Status</th><th scope="col" className="text-end">Action</th></tr></thead>
                        <tbody>
                            {jobs.map((job) => (
                                <tr key={job.id}>
                                    <td>{job.operation}</td>
                                    <td>#{job.subject_id}</td>
                                    <td><span className={`badge ${job.status === 'processing' ? 'text-bg-primary' : 'text-bg-light'}`}>{job.status}</span></td>
                                    <td className="text-end">
                                        {job.operation === 'review' && (
                                            <button className="btn btn-sm btn-outline-secondary text-nowrap" type="button"
                                                disabled={Boolean(cancelling)} onClick={() => cancel(job)}>
                                                {cancelling === job.id ? 'Cancelling…' : 'Cancel review'}
                                            </button>
                                        )}
                                    </td>
                                </tr>
                            ))}
                            {!jobs.length && <tr><td colSpan={4} className="text-body-secondary py-3">No pending or running jobs.</td></tr>}
                        </tbody>
                    </table>
                </div>
            </div>
        </section>
    );
}
