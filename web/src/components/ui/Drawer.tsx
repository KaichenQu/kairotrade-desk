import { Dialog, type DialogProps } from './Dialog';

export function Drawer({ side = 'right', className = '', ...props }: DialogProps & { side?: 'right' }) {
  return <Dialog {...props} className={`ui-drawer ui-drawer-${side} ${className}`} />;
}
export default Drawer;
