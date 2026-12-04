import { LockKeyhole } from 'lucide-react';
import { Button } from '../../components/ui/button';
import { ui } from '../../i18n';

export default function StrategySignIn({ message, onSignIn }: { message: string; onSignIn: () => void }) {
  return <div className="strategy-sign-in" role="status">
    <span className="strategy-sign-in-icon"><LockKeyhole size={28} aria-hidden="true" /></span>
    <p>{message}</p>
    <Button type="button" onClick={onSignIn}>{ui('登录', 'Sign in')}</Button>
  </div>;
}
