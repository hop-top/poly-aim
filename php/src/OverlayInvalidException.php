<?php

declare(strict_types=1);

namespace HopTop\Aim;

/** The overlay cannot be read, fetched or validated (code AIM_OVERLAY_INVALID). */
final class OverlayInvalidException extends \RuntimeException
{
    public const CODE = Overlay::CODE_INVALID;
}
