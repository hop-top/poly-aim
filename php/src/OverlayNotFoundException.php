<?php

declare(strict_types=1);

namespace HopTop\Aim;

/** An explicitly named overlay file does not exist (code AIM_OVERLAY_NOT_FOUND). */
final class OverlayNotFoundException extends \RuntimeException
{
    public const CODE = Overlay::CODE_NOT_FOUND;
}
