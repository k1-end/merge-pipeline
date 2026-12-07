import { useEffect, useState } from 'react';
import { Link, useLoaderData, useRouteLoaderData } from 'react-router';
import { api, localTime } from '../api';
import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { Notice, PageHeading, Panel, PostButton } from '../components/AdminUi';
import { usePolling } from './Lists';
import SourceForm from './SourceForm';
import ProjectForm from './ProjectForm';
import ProviderForm from './ProviderForm';
import MergeRequest from './MergeRequest';
import Review from './Review';

const reviewURL = (id) => `/dashboard/reviews/${id}`;
const activeReview = (status) => ['queued', 'running'].includes(status);

export function Settings({ type }) {
    const { item, options, sources, providers } = useLoaderData();
    const editing = Boolean(item);
    const backUrl = `/dashboard/${type}`;
    const props = { editing, backUrl, action: `/${type}${editing ? `/${item.id}` : ''}` };
    usePolling(type === 'providers' && ['queued', 'running'].includes(item?.last_test?.status));
    if (type === 'sources') return <SourceForm key={props.action} {...props} values={item || { is_active: true, sync_enabled: true }} webhookUrl={item?.webhook_path} />;
    if (type === 'projects') return <ProjectForm key={props.action} {...props} title={editing ? 'Edit project' : 'Add project'}
        values={item || { is_active: true, default_branch: 'main' }} sources={sources} providers={providers} />;
    const test = item?.last_test;
    return <ProviderForm key={props.action} {...props} values={item || { is_active: true, max_tokens_per_request: 2000, temperature: 0.2, input_cost_per_million: 0, output_cost_per_million: 0 }}
        types={options.provider_types} openCodeEndpoints={options.opencode_endpoints || []} reasoningEfforts={options.reasoning_efforts || []}
        connection={editing ? { testUrl: `/providers/${item.id}/test`, lastTest: test && { status: test.status, time: localTime(test.completed_at || test.created_at), error: test.error_message } } : null} />;
}

export function SizeLabels() {
    const { policy, counts } = useLoaderData();
    const sizes = ['XS', 'S', 'M', 'L'];
    const fields = sizes.map((size) => `${size.toLowerCase()}_max`);
    return <>
        <PageHeading title="Size labels" action={<PostButton action="/size-labels/relabel">Relabel active requests</PostButton>} />
        <Panel narrow title="Size policy">
            <p>Revision {policy.revision} · {counts.applied} applied. Requests above the L limit are labeled XL.</p>
            <SettingsForm action="/size-labels" method="PATCH" checkboxes={['enabled']} numbers={fields} submit="Save policy">
                <Checkbox name="enabled" label="Enable size labels" checked={policy.enabled} />
                {fields.map((field, i) => <Field key={field} label={`${sizes[i]} maximum`} name={field} type="number" min="0" max="4294967295" required defaultValue={policy[field]} />)}
            </SettingsForm>
        </Panel>
    </>;
}

export function RequestDetail() {
    const mr = useLoaderData();
    const path = `/merge-requests/${mr.id}`;
    return <MergeRequest mr={{ ...mr, updated: localTime(mr.updated_at) }} changes={mr.changes} discussion={mr.discussions}
        reviews={mr.reviews.map((review) => ({ ...review, url: reviewURL(review.id), created: localTime(review.created_at) }))}
        actions={{ back: '/dashboard/merge-requests', review: `${path}/review`, publish: `${path}/comments`, state: `${path}/state` }} />;
}

export function ReviewDetail() {
    const review = useLoaderData();
    usePolling(activeReview(review.status));
    const path = `/reviews/${review.id}`;
    return <Review review={{ ...review, created: localTime(review.created_at), completed: localTime(review.completed_at), message: review.error_message || review.summary }}
        mergeRequest={{ url: `/dashboard/merge-requests/${review.merge_request_id}`, title: review.title }} logUrl={`${reviewURL(review.id)}/execution-log`}
        publishUrl={`${path}/comments`} findings={review.findings.map((finding) => ({ ...finding, resolutionUrl: `${path}/findings/${finding.id}/resolution` }))} />;
}

export function ExecutionLog() {
    const { id } = useLoaderData();
    return <Log key={id} id={id} />;
}

function Log({ id }) {
    const { user } = useRouteLoaderData('staff');
    const [log, setLog] = useState({ items: [], status: '' });
    const [error, setError] = useState(null);
    useEffect(() => {
        const controller = new AbortController();
        let timer;
        let cursor = 0;
        async function poll() {
            try {
                const result = await api(`/reviews/${id}/execution-log?after_sequence=${cursor}`, { signal: controller.signal });
                if (controller.signal.aborted) return;
                cursor = result.next_sequence;
                setError(null);
                setLog((previous) => ({ items: [...previous.items, ...result.items], status: result.status }));
                if (result.has_more || activeReview(result.status)) timer = setTimeout(poll, result.has_more ? 0 : 2000);
            } catch (failure) {
                if (!controller.signal.aborted) setError(failure);
            }
        }
        void poll();
        return () => { controller.abort(); clearTimeout(timer); };
    }, [id, user.id]);
    return <><Link to={reviewURL(id)}>← Review #{id}</Link><PageHeading title={`Execution log · Review #${id}`} />
        <Notice error={error} /><p role="status">{log.status || 'Loading log…'}</p>
        <Panel><pre className="mb-0 admin-multiline">{log.items.map((line) => `[${line.stream}] ${line.text}`).join('') || (log.status && 'No log entries yet.')}</pre></Panel>
    </>;
}
