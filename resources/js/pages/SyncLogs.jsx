import { Badge, DataTable, PageHeading } from '../components/AdminUi';

export default function SyncLogs({ items }) {
    return <>
        <PageHeading title="Sync logs" />
        <DataTable items={items} columns={['Project', 'Operation', 'Status', 'New / Updated', 'Errors', 'Started']} empty="No sync logs yet.">
            {(log) => <tr key={log.id}>
                <td>#{log.project_id}</td><td>{log.operation}</td><td><Badge>{log.status}</Badge></td>
                <td>{log.new} / {log.updated}</td><td>{log.errors}</td><td>{log.started}</td>
            </tr>}
        </DataTable>
    </>;
}
