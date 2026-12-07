import { Link } from 'react-router';
import { Badge, PageHeading, Panel, PostButton } from '../components/AdminUi';

export default function Review({ review, mergeRequest, findings, logUrl, publishUrl }) {
    return <>
        <Link className="admin-back" to={mergeRequest.url}>← {mergeRequest.title}</Link>
        <PageHeading title={`Review #${review.id}`} />
        <Panel>
            <p><Badge>{review.status}</Badge> · {review.provider} · {review.model}</p>
            <p>{review.input_tokens} input tokens · {review.output_tokens} output tokens · ${review.cost_usd} estimated · {review.duration_ms} ms</p>
            <p>Created {review.created} · Completed {review.completed}</p>
            {review.head_sha && <p>Revision <code>{review.head_sha}</code> · Base <code>{review.base_sha}</code></p>}
            {review.message && <p className="admin-multiline">{review.message}</p>}
            <div className="admin-actions">
                <Link to={logUrl}>Execution log</Link>
                {review.job_id && <Link to={`/dashboard/jobs/${review.job_id}`}>Job #{review.job_id}</Link>}
                {['failed', 'cancelled', 'completed'].includes(review.status) && <PostButton action={`${publishUrl.replace(/\/comments$/, '')}/rerun`} destination={(result) => `/dashboard/reviews/${result.review_id}`}>Rerun review</PostButton>}
                {review.status === 'completed' && <PostButton action={publishUrl} primary>Post findings</PostButton>}
            </div>
        </Panel>
        <Panel title="Findings">
            {findings.map((finding) => <article key={finding.id} className="admin-record">
                <h3 className="h6">{finding.file_path || 'Repository-level finding'}{finding.line_number ? `:${finding.line_number}` : ''}</h3>
                <p>{finding.comment_type} {finding.severity} · <Badge>{finding.publication_status}</Badge> {finding.publication_error}</p>
                <p className="admin-multiline">{finding.content}</p>
                {finding.anchor && <p>Anchor: <code>{finding.anchor.path}:{finding.anchor.line}</code> {finding.anchor.fallback && '(fallback)'}</p>}
                <PostButton action={finding.resolutionUrl} method="PATCH" fields={{ resolved: !finding.resolved }}>
                    {finding.resolved ? 'Reopen finding' : 'Mark resolved locally'}
                </PostButton>
            </article>)}
            {!findings.length && <p className="mb-0">No findings recorded.</p>}
        </Panel>
    </>;
}
