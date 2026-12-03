import { Link } from '@inertiajs/react';
import { Badge, DataTable, PageHeading } from '../components/AdminUi';

export default function Reviews({ items }) {
    return <>
        <PageHeading title="Reviews" />
        <DataTable items={items} columns={['Review', 'Provider', 'Status', 'Estimated cost', 'Created']} empty="No reviews yet.">
            {(review) => <tr key={review.id}>
                <td><Link href={review.url}>#{review.id} {review.title}</Link></td><td>{review.provider}</td>
                <td><Badge>{review.status}</Badge></td><td>${review.cost ?? ''}</td><td>{review.created}</td>
            </tr>}
        </DataTable>
    </>;
}
