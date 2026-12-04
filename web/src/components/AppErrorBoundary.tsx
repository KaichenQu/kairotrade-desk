import { Component, type ReactNode } from "react";
import { ui } from "../i18n";
import { StateLine } from "./ui/StateLine";

type Props = { children: ReactNode; resetKey?: string };

export default class AppErrorBoundary extends Component<Props, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidUpdate(previous: Props) {
    if (this.state.failed && previous.resetKey !== this.props.resetKey) this.setState({ failed: false });
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <StateLine kind="error" action={{ label: ui("重新加载", "Reload"), onClick: () => window.location.reload() }}>
        {ui("页面加载失败", "This page failed to load")}
      </StateLine>
    );
  }
}
