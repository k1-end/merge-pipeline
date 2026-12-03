import { Form } from '@inertiajs/react';
import { Field } from '../components/AdminFields';
import { Notices, PageHeading, Panel } from '../components/AdminUi';

export default function Login({ action, email }) {
    return <main className="admin-login">
        <p className="app-brand mb-3">Merge Pipeline</p>
        <Notices />
        <Panel>
            <PageHeading title="Staff sign in" />
            <Form action={action} method="post" className="admin-fields"
                resetOnError={['password']} disableWhileProcessing>
                <Field label="Email" name="email" type="email" required autoComplete="username" defaultValue={email} />
                <Field label="Password" name="password" type="password" required autoComplete="current-password" />
                <div><button className="btn btn-primary" type="submit">Sign in</button></div>
            </Form>
        </Panel>
    </main>;
}
