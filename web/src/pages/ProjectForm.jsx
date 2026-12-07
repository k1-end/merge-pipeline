import { Checkbox, Field, SettingsForm } from '../components/AdminFields';
import { PageHeading, Panel } from '../components/AdminUi';

const flags = {
    is_active: 'Active',
    auto_review_enabled: 'Automatically review new revisions',
    review_on_draft: 'Automatically review drafts',
    auto_post_comments_enabled: 'Automatically post findings',
};

export default function ProjectForm({ title, values, editing, action, backUrl, sources, providers }) {
    return <>
        <PageHeading title={title} />
        <Panel narrow>
            <SettingsForm action={action} method={editing ? 'PATCH' : 'POST'} backUrl={backUrl} submit="Save project" checkboxes={Object.keys(flags)}>
                {!editing && <>
                    <Field label="Git source" name="source_id" as="select" required defaultValue="">
                        <option value="">Choose a source</option>
                        {sources.map((source) => <option value={source.id} key={source.id}>{source.name}</option>)}
                    </Field>
                    <Field label="Remote project ID" name="external_id" inputMode="numeric" required />
                    <Field label="Name" name="name" required />
                    <Field label="Full name (namespace/repository)" name="full_name" required />
                    <Field label="Web URL" name="web_url" type="url" required />
                    <Field label="Default branch" name="default_branch" defaultValue={values.default_branch} required />
                </>}
                <Field label="Clone URL" name="clone_url" type="url" defaultValue={values.clone_url ?? ''} />
                <Field label="AI provider" name="ai_provider_id" as="select" defaultValue={values.ai_provider_id ?? ''}>
                    <option value="">Active default provider</option>
                    {providers.map((provider) => <option key={provider.id} value={provider.id}>{provider.name}</option>)}
                </Field>
                {Object.entries(flags).map(([name, label]) => <Checkbox key={name} name={name} label={label} checked={values[name]} />)}
            </SettingsForm>
        </Panel>
    </>;
}
