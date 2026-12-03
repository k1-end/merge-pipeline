import { Link } from '@inertiajs/react';
import { Badge, DataTable, PageHeading, PostButton } from '../components/AdminUi';

export default function ConfigurationList({ kind, items, addUrl }) {
    const isSources = kind === 'sources';
    const title = isSources ? 'Git sources' : 'AI providers';

    return <>
        <PageHeading title={title} action={<Link className="btn btn-primary" href={addUrl}>{isSources ? 'Add Git source' : 'Add AI provider'}</Link>} />
        <DataTable items={items} columns={['Name', 'Type', 'Configuration', 'Actions']} empty="Nothing configured yet.">
            {(item) => <tr key={item.id}>
                <td>{item.name}</td><td>{item.type}</td>
                <td><Badge>{item.is_active ? 'Active' : 'Inactive'}</Badge> {item.configuration} {item.is_default && '· Default'}</td>
                <td><div className="admin-actions">
                    <Link href={item.editUrl}>Edit</Link>
                    {item.testUrl && <PostButton action={item.testUrl}>Test connection</PostButton>}
                    {item.importUrl && <PostButton action={item.importUrl} primary>Discover projects</PostButton>}
                </div></td>
            </tr>}
        </DataTable>
    </>;
}
