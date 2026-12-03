import { Link, usePage } from '@inertiajs/react';
import { useEffect, useState } from 'react';
import { PageHeading, PostButton } from '../components/AdminUi';
import LiveQueue from '../components/LiveQueue';

const metricLabels = {
    active: 'Active projects',
    open: 'Open merge requests',
    pending: 'Pending reviews',
    unresolved: 'Unresolved findings',
};

function ServerClock({ zone, text }) {
    const [time, setTime] = useState(text);

    useEffect(() => {
        const format = new Intl.DateTimeFormat('en', {
            timeZone: zone, weekday: 'short', month: 'short', day: 'numeric',
            hour: '2-digit', minute: '2-digit', second: '2-digit', timeZoneName: 'short',
        });
        const tick = () => setTime(format.format(new Date()));
        tick();
        const timer = setInterval(tick, 1000);
        return () => clearInterval(timer);
    }, [zone]);

    return <time className="text-body-secondary small">{time}</time>;
}

function Activity({ title, items, empty }) {
    return (
        <section className="card h-100" aria-label={title}>
            <div className="card-header"><h2>{title}</h2></div>
            <ul className="list-group list-group-flush">
                {items.map((item) => (
                    <li className="list-group-item" key={item.id}>
                        <Link className="activity-link" href={item.url}>{item.title}</Link>
                        <div className="activity-detail small text-body-secondary">
                            <span className="badge text-bg-light">{item.status}</span>
                            {item.provider && <span>{item.provider}</span>}
                            <span>{item.time}</span>
                        </div>
                    </li>
                ))}
                {!items.length && <li className="list-group-item text-body-secondary">{empty}</li>}
            </ul>
        </section>
    );
}

export default function Dashboard({ metrics, recent, reviews, tasks, actions, clock }) {
    const { csrfToken } = usePage().props;

    return (
        <>
            <PageHeading title="Operations dashboard" subtitle={<ServerClock {...clock} />}
                action={<PostButton action={actions.sync} primary>Sync merge requests</PostButton>} />
            <dl className="row g-3 mb-3">
                {Object.entries(metricLabels).map(([key, label]) => (
                    <div className="col-6 col-xl-3" key={key}>
                        <div className="card widget-chart h-100">
                            <dt className="widget-subheading">{label}</dt>
                            <dd className="widget-numbers">{metrics[key]}</dd>
                        </div>
                    </div>
                ))}
            </dl>
            <LiveQueue initialJobs={tasks} queueUrl={actions.queue} cancelUrl={actions.cancel} csrf={csrfToken} />
            <div className="row g-3 mt-0">
                <div className="col-xl-6"><Activity title="Recently opened merge requests" items={recent} empty="No merge requests yet." /></div>
                <div className="col-xl-6"><Activity title="Recent reviews" items={reviews} empty="No reviews yet." /></div>
            </div>
        </>
    );
}
