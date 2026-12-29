# Creating or changing a shared notification policy

A policy applies to every alert in the organization that uses policy routing, so
a change made for one service can reroute the others.

1. **Get approval for this policy.** Show its exact name, expression, and ordered
   channels, and say that other services' alerts can match it. Approval of the
   monitoring plan does not cover it. Ask and end your turn, unless the user
   already approved these exact details.
2. **Check what exists** with `signoz_list_notification_policies`. A fired alert's
   `severity` is the name of its threshold tier, not a rule label. If a policy
   already gives the approved route, reuse it and write nothing. Confirm each
   channel's `displayName` with `signoz_list_notification_channels`.
3. **Write once** with `signoz_create_notification_policy`. To change a policy,
   read it with `signoz_get_notification_policy`, keep everything the user did
   not mention, including the channel order, and call
   `signoz_update_notification_policy`.
4. **Verify the saved policy.** Compare the name, expression, and channels that
   the write returned with what was approved. After a timeout or a failed
   verification, check `signoz_list_notification_policies` and do not repeat the
   write. Until the policy is verified, create no alert that depends on it. If
   you cannot read it, ask the operator to check it.
5. **Report the write**: SigNoz accepted it (`mutationCommitted: true`), its
   outcome is unknown, or missing access or tools prevented it. Give the policy's
   name, its ID if one was returned, its channels, and what is left to verify. A
   saved destination does not prove that a notification was delivered.
6. **Roll back only with approval.** First check whether the policy changed
   since you created it, and which other alerts would lose their route. Delete
   only the confirmed ID with `signoz_delete_notification_policy`, and verify
   that it is gone. Leave reused policies and all channels in place.
