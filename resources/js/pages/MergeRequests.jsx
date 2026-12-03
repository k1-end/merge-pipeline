import { Form, Link } from '@inertiajs/react';
import { Field } from '../components/AdminFields';
import { Badge, DataTable, PageHeading, Panel, PostButton } from '../components/AdminUi';

const states = ['opened', 'draft', 'closed', 'merged'];
const reviewStatuses = ['none', 'pending', 'processing', 'completed', 'failed', 'cancelled'];

export default function MergeRequests({ items, projects, filters, listUrl, reviewFilteredUrl }) {
    return <>
        <PageHeading title="Merge requests" action={<PostButton action={reviewFilteredUrl} fields={Object.entries(filters)}>Review all matching requests</PostButton>} />
        <Panel>
            <Form action={listUrl} method="get" className="admin-filters" disableWhileProcessing>
                <Field label="Project" as="select" name="project" defaultValue={filters.project ?? ''}>
                    <option value="">All projects</option>
                    {projects.map((project) => <option key={project.id} value={project.id}>{project.full_name}</option>)}
                </Field>
                <Field label="Author" name="author" defaultValue={filters.author ?? ''} />
                <Field label="Title" name="name" defaultValue={filters.name ?? ''} />
                <Field label="State" as="select" name="status" defaultValue={filters.status ?? ''}>
                    <option value="">All states</option>
                    {states.map((state) => <option key={state}>{state}</option>)}
                </Field>
                <Field label="Latest review" as="select" name="review_status" defaultValue={filters.review_status ?? ''}>
                    <option value="">Any</option>
                    {reviewStatuses.map((status) => <option key={status}>{status}</option>)}
                </Field>
                <div><button className="btn btn-primary" type="submit">Filter</button></div>
            </Form>
        </Panel>
        <DataTable items={items} columns={['Request', 'Author', 'State', 'Size', 'Latest review', 'Updated']} empty="No matching merge requests.">
            {(mr) => <tr key={mr.id}>
                <td><Link href={mr.url}>#{mr.external_iid} {mr.title}</Link><small className="admin-secondary">{mr.project}</small></td>
                <td>{mr.author_username}</td><td><Badge>{mr.state}</Badge></td><td>{mr.size ?? '—'}</td>
                <td>{mr.latestReview ? <Link href={mr.latestReview.url}>{mr.latestReview.status}</Link> : '—'}</td><td>{mr.updated}</td>
            </tr>}
        </DataTable>
    </>;
}
