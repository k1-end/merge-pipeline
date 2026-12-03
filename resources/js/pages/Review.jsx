import { Link } from '@inertiajs/react';
import { Badge, PageHeading, Panel, PostButton } from '../components/AdminUi';

export default function Review({ review, mergeRequest, findings, logUrl, publishUrl }) {
    return <>
        <Link className="admin-back" href={mergeRequest.url}>← {mergeRequest.title}</Link>
        <PageHeading title={`Review #${review.id}`} />
        <Panel>
            <p><Badge>{review.status}</Badge> · {review.provider} · {review.model}</p>
            <p>{review.input_tokens} input tokens · {review.output_tokens} output tokens · ${review.cost_usd} estimated · {review.duration_ms} ms</p>
            <p>Created {review.created} · Completed {review.completed}</p>
            {review.head_sha && <p>Revision <code>{review.head_sha}</code> · Base <code>{review.base_sha}</code></p>}
            {review.message && <p className="admin-multiline">{review.message}</p>}
            <div className="admin-actions">
                <a href={logUrl}>Execution log</a>
                {review.status === 'completed' && <PostButton action={publishUrl} primary>Post findings</PostButton>}
            </div>
        </Panel>
        <Panel title="Findings">
            {findings.map((finding) => <article key={finding.id} className="admin-record">
                <h3 className="h6">{finding.file_path || 'Repository-level finding'}{finding.line_number ? `:${finding.line_number}` : ''}</h3>
                <p>{finding.comment_type} {finding.severity} · <Badge>{finding.publication_status}</Badge> {finding.publication_error}</p>
                <p className="admin-multiline">{finding.content}</p>
                {finding.anchor && <p>Anchor: <code>{finding.anchor.path}:{finding.anchor.line}</code> {finding.anchor.fallback && '(fallback)'}</p>}
                <PostButton action={finding.resolutionUrl} fields={[["resolved", finding.resolved ? '0' : '1']]}>
                    {finding.resolved ? 'Reopen finding' : 'Mark resolved locally'}
                </PostButton>
            </article>)}
            {!findings.length && <p className="mb-0">No findings recorded.</p>}
        </Panel>
    </>;
}
