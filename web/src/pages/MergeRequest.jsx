import { externalURL } from '../api';
import { Link } from 'react-router';
import { Badge, PageHeading, Panel, PostButton } from '../components/AdminUi';

export default function MergeRequest({ mr, reviews, changes, discussion, actions }) {
    const stateActions = mr.state === 'merged' ? [] : mr.state === 'closed' ? ['reopen'] : mr.state === 'draft' ? ['close'] : ['close', 'merge'];

    return <>
        <Link className="admin-back" to={actions.back}>← Merge requests</Link>
        <PageHeading title={`#${mr.external_iid} ${mr.title}`} />
        <Panel>
            <p>{mr.project} · {mr.author_username} · <Badge>{mr.state}</Badge> {mr.size}</p>
            <p><code>{mr.source_branch}</code> → <code>{mr.target_branch}</code> · {mr.updated}</p>
            {mr.description && <p className="admin-multiline">{mr.description}</p>}
            <div className="admin-actions">
                {mr.web_url && <a href={externalURL(mr.web_url)} rel="noreferrer">Open on Git host</a>}
                <PostButton action={actions.review} destination={(result) => `/dashboard/reviews/${result.review_id}`} primary>Run review</PostButton>
                <PostButton action={actions.publish}>Post latest findings</PostButton>
                {stateActions.map((name) => <PostButton key={name} action={actions.state} fields={{ action: name }}
                    confirm="Apply this change on the Git host?">{name[0].toUpperCase() + name.slice(1)}</PostButton>)}
            </div>
        </Panel>
        <Panel title="Reviews">
            <ul className="mb-0">
                {reviews.map((review) => <li key={review.id}>
                    <Link to={review.url}>Review #{review.id}</Link> · {review.provider} · <Badge>{review.status}</Badge> · {review.created}
                </li>)}
                {!reviews.length && <li>No reviews yet.</li>}
            </ul>
        </Panel>
        <Panel title="Changed files">
            {changes.map((change) => <details key={change.id} className="admin-diff">
                <summary><Badge>{change.change_type}</Badge> <code>{change.file_path}</code>
                    {change.change_type === 'renamed' && ` (from ${change.old_path})`}</summary>
                <pre>{change.diff || 'No text diff available.'}</pre>
            </details>)}
            {!changes.length && <p className="mb-0">No changes have been synchronized.</p>}
        </Panel>
        <Panel title="Remote discussion">
            {mr.discussion_error && <p>{mr.discussion_error}</p>}
            {discussion.map((note) => <article key={note.id} className="admin-record">
                <p><strong>{note.author_username}</strong> · {note.state || (note.file_path ? 'inline comment' : 'comment')}
                    {note.file_path && <> <code>{note.file_path}:{note.line}</code></>}
                    {note.is_resolvable && ` · ${note.is_resolved ? 'Resolved' : 'Unresolved'}`}
                    {note.linked_finding_id && ' · AI finding'}
                    {note.web_url && <> · <a href={externalURL(note.web_url)} rel="noreferrer">On Git host</a></>}</p>
                <p className="admin-multiline mb-0">{note.body}</p>
            </article>)}
            {!discussion.length && <p className="mb-0">No remote discussion items.</p>}
        </Panel>
    </>;
}
