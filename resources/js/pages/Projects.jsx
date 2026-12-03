import { Link } from '@inertiajs/react';
import { Badge, DataTable, PageHeading, PostButton } from '../components/AdminUi';

export default function Projects({ items, addUrl, sourcesUrl }) {
    return <>
        <PageHeading title="Projects" action={<Link className="btn btn-primary" href={addUrl}>Add project</Link>} />
        <DataTable items={items} columns={['Project', 'Source', 'Provider', 'Cache', 'Last sync', 'Actions']}
            empty={<>Discover repositories from a <Link href={sourcesUrl}>Git source</Link>.</>}>
            {(project) => <tr key={project.id}>
                <td>{project.full_name}<small className="admin-secondary">{project.is_active ? 'Active' : 'Inactive'} · Auto-review {project.auto_review_enabled ? 'on' : 'off'}</small></td>
                <td>{project.source}</td><td>{project.provider}</td>
                <td><Badge>{project.cache_status}</Badge>{project.cache_error && <small className="admin-secondary">{project.cache_error}</small>}</td>
                <td>{project.synced}</td>
                <td><div className="admin-actions">
                    <Link href={project.editUrl}>Edit</Link>
                    {project.syncUrl && <PostButton action={project.syncUrl}>Sync</PostButton>}
                    {project.cloneUrl && <PostButton action={project.cloneUrl}>Clone cache</PostButton>}
                </div></td>
            </tr>}
        </DataTable>
    </>;
}
