import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { PageHeading, Panel, PostButton } from '../components/AdminUi';

const thresholds = { xs_max: 'XS max', s_max: 'S max', m_max: 'M max', l_max: 'L max' };

export default function SizeLabels({ policy, counts, action, relabelUrl }) {
    return <>
        <PageHeading title="Size labels" action={<PostButton action={relabelUrl}>Relabel open requests</PostButton>} />
        <Panel narrow>
            <p>Labels use added plus deleted lines. Revision {policy.revision} · {counts.completed ?? 0} complete · {counts.failed ?? 0} failed</p>
            <SettingsForm action={action} submit="Save size policy" checkboxes={['enabled']}>
                <Checkbox name="enabled" label="Enable size labels" checked={policy.enabled} />
                <div className="admin-field-grid">
                    {Object.entries(thresholds).map(([name, label]) => <Field key={name} name={name} label={label} type="number"
                        min={0} required defaultValue={policy[name]} />)}
                </div>
            </SettingsForm>
        </Panel>
    </>;
}
